package clientcore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

const helperProtocol = "1.0.1-m4b"
const helperFrameLimit = 1 << 20
const defaultHelperSocket = "/run/ainm/helper.sock"
const installedHelper = "/usr/lib/ainm/ainm-helper"

type helperIPC struct {
	socket string
	// Leave space for the owner connection and status checks within the
	// helper's four-peer limit.
	readers chan struct{}
}

func newHelperIPC(socket string) *helperIPC {
	if socket == "" {
		socket = defaultHelperSocket
	}
	return &helperIPC{readers: make(chan struct{}, 1), socket: socket}
}

func (h *helperIPC) dial(ctx context.Context) (net.Conn, error) {
	return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", h.socket)
}

type helperFault struct {
	Code string
}

func (f *helperFault) Error() string { return "helper returned " + f.Code }

var requestNumber atomic.Uint64

// One request in flight per socket. Only StartCore, reload and StopCore
// share a persistent socket. Cancelling a telemetry request cannot break
// the ownership connection and tear down the user's tunnel.
func exchange(ctx context.Context, conn net.Conn, op string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	timeout := 10 * time.Second
	if op == "StartCore" || op == "StopCore" {
		timeout = 45 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	id := strconv.FormatUint(requestNumber.Add(1), 10)
	req := struct {
		ID     string `json:"id"`
		Op     string `json:"op"`
		Params any    `json:"params,omitempty"`
	}{id, op, params}
	b, err := json.Marshal(req)
	if err != nil || len(b)+1 > helperFrameLimit {
		return errors.New("invalid helper request")
	}
	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()); close(done) })
	defer func() {
		if !stop() {
			<-done
		}
	}()
	if _, err = conn.Write(append(b, '\n')); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(conn, helperFrameLimit)).ReadBytes('\n')
	if err != nil {
		return err
	}
	var reply struct {
		ID     string
		OK     *bool
		Result json.RawMessage
		Error  *struct{ Code, Message string }
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if dec.Decode(&reply) != nil || dec.Decode(new(any)) != io.EOF || reply.ID != id || reply.OK == nil {
		return errors.New("invalid helper response")
	}
	if !*reply.OK && reply.Error != nil && len(reply.Result) == 0 {
		return &helperFault{reply.Error.Code}
	}
	if !*reply.OK || reply.Error != nil || len(reply.Result) == 0 || reply.Result[0] != '{' {
		return errors.New("invalid helper result")
	}
	if result == nil {
		result = &struct{}{}
	}
	// Status must remain readable across protocol upgrades so the UI can
	// offer an update even if the newer service has additional status fields.
	if op == "Status" {
		return json.Unmarshal(reply.Result, result)
	}
	dec = json.NewDecoder(bytes.NewReader(reply.Result))
	dec.DisallowUnknownFields()
	return dec.Decode(result)
}

func (h *helperIPC) call(ctx context.Context, op string, params, result any) error {
	select {
	case h.readers <- struct{}{}:
		defer func() { <-h.readers }()
	case <-ctx.Done():
		return ctx.Err()
	}
	conn, err := h.dial(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return exchange(ctx, conn, op, params, result)
}

type helperStatus struct{ Version, Protocol, State string }

func (h *helperIPC) status(ctx context.Context, version string) (port.HelperState, helperStatus) {
	state, answer, conn := h.openStatus(ctx, version)
	if conn != nil {
		conn.Close()
	}
	return state, answer
}

// Retaining the checked socket binds StartCore to the instance whose
// protocol and build version we just verified.
func (h *helperIPC) openStatus(ctx context.Context, version string) (port.HelperState, helperStatus, net.Conn) {
	var answer helperStatus
	if h == nil {
		return port.HelperState{State: port.HelperUnsupported}, answer, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := h.dial(ctx)
	if err == nil {
		err = exchange(ctx, conn, "Status", nil, &answer)
	}
	s := port.HelperState{State: port.HelperUnavailable}
	switch {
	case errors.Is(err, os.ErrNotExist):
		// An installed but stopped service can also have no runtime socket.
		if _, statErr := os.Stat(installedHelper); h.socket != defaultHelperSocket || errors.Is(statErr, os.ErrNotExist) {
			s.State = port.HelperNotInstalled
		}
	case err != nil || answer.Version == "" || answer.Protocol == "":
	case answer.Version != version || answer.Protocol != helperProtocol:
		s.State, s.Version = port.HelperOutdated, answer.Version
	case answer.State == "idle" || answer.State == "running" || answer.State == "failed":
		s.State, s.Version = port.HelperReady, answer.Version
	}
	if s.State != port.HelperReady && conn != nil {
		conn.Close()
		conn = nil
	}
	return s, answer, conn
}
