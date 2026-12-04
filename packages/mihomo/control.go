package mihomo

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/websocket"
)

func (m *Manager) selectAllocation(ctx context.Context, id string) error {
	body, _ := json.Marshal(map[string]string{"name": id})
	return m.request(ctx, "PUT", "/proxies/"+Group, body, nil)
}

func (m *Manager) Select(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil || m.cmd == nil {
		return errors.New("kernel stopped")
	}
	if !slices.Contains(m.cfg.ids, id) {
		return errors.New("unknown allocation")
	}
	g := m.cfg
	if id == g.selected {
		return m.selectAllocation(ctx, id)
	}
	g.selected = id
	path, err := m.stage(ctx, g)
	if err != nil {
		return err
	}
	if err = m.selectAllocation(ctx, id); err != nil {
		return m.rollback(path, err)
	}
	return m.commitConfig(path, g)
}

type Connection struct {
	ID       string
	Metadata struct {
		Network, Host, DestinationIP, DestinationPort string
	}
	Chains            []string
	Rule, RulePayload string
	Upload, Download  int64
	Start             time.Time
}
type Connections struct{ Connections []Connection }
type Traffic struct{ Up, Down int64 }
type LogField struct{ Key, Value string }
type Log struct {
	Time, Level, Message string
	Fields               []LogField
}

func (m *Manager) Connections(ctx context.Context) ([]Connection, error) {
	var list Connections
	err := m.request(ctx, "GET", "/connections", nil, &list)
	return list.Connections, err
}
func (m *Manager) CloseConnection(ctx context.Context, id string) error {
	if id == "" {
		return errors.New("missing connection ID")
	}
	return m.request(ctx, "DELETE", "/connections/"+url.PathEscape(id), nil, nil)
}
func (m *Manager) Delay(ctx context.Context, id, probeURL string, timeout time.Duration) (time.Duration, error) {
	if timeout <= 0 {
		return 0, errors.New("invalid delay timeout")
	}
	q := url.Values{"url": {probeURL}, "timeout": {strconv.FormatInt(timeout.Milliseconds(), 10)}}
	var result struct{ Delay int64 }
	err := m.request(ctx, "GET", "/proxies/"+url.PathEscape(id)+"/delay?"+q.Encode(), nil, &result)
	return time.Duration(result.Delay) * time.Millisecond, err
}
func (m *Manager) QueryDNS(ctx context.Context, name, typ string) ([]netip.Addr, error) {
	if typ != "A" && typ != "AAAA" {
		return nil, errors.New("expected A or AAAA")
	}
	qtype := dnsmessage.TypeA
	if typ == "AAAA" {
		qtype = dnsmessage.TypeAAAA
	}
	domain, err := dnsmessage.NewName(strings.TrimSuffix(name, ".") + ".")
	if err != nil {
		return nil, err
	}
	var nonce [2]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	query := dnsmessage.Message{Header: dnsmessage.Header{ID: binary.BigEndian.Uint16(nonce[:]), RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: domain, Type: qtype, Class: dnsmessage.ClassINET}}}
	packet, err := query.Pack()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	if m.ctx.Err() != nil {
		return nil, m.ctx.Err()
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", m.DNSAddress())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	interrupt := context.AfterFunc(ctx, func() { conn.Close() })
	defer interrupt()
	frame := binary.BigEndian.AppendUint16(nil, uint16(len(packet)))
	if _, err = conn.Write(append(frame, packet...)); err != nil {
		return nil, err
	}
	if _, err = io.ReadFull(conn, frame); err != nil {
		return nil, err
	}
	reply := make([]byte, binary.BigEndian.Uint16(frame))
	if _, err = io.ReadFull(conn, reply); err != nil {
		return nil, err
	}
	var msg dnsmessage.Message
	if err = msg.Unpack(reply); err != nil {
		return nil, err
	}
	if !msg.Response || msg.ID != query.ID || (msg.RCode != dnsmessage.RCodeSuccess && msg.RCode != dnsmessage.RCodeNameError) {
		return nil, errors.New("unsuccessful DNS response")
	}
	var addrs []netip.Addr
	for _, rr := range msg.Answers {
		switch a := rr.Body.(type) {
		case *dnsmessage.AResource:
			if typ == "A" {
				addrs = append(addrs, netip.AddrFrom4(a.A))
			}
		case *dnsmessage.AAAAResource:
			if typ == "AAAA" {
				addrs = append(addrs, netip.AddrFrom16(a.AAAA))
			}
		}
	}
	return addrs, nil
}

// Stream methods block until cancellation, a transport error, or a consumer error.
func stream[T any](ctx context.Context, m *Manager, path string, consume func(T) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	conn, err := dial(ctx, m.socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	interrupt := context.AfterFunc(ctx, func() { conn.Close() })
	defer interrupt()
	cfg, err := websocket.NewConfig("ws://localhost"+path, "http://localhost")
	if err != nil {
		return err
	}
	if err = conn.SetDeadline(time.Now().Add(8 * time.Second)); err != nil {
		return err
	}
	ws, err := websocket.NewClient(cfg, conn)
	if err != nil {
		return err
	}
	if err = conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	for {
		var item T
		if err := websocket.JSON.Receive(ws, &item); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if err := consume(item); err != nil {
			return err
		}
	}
}
func (m *Manager) StreamConnections(ctx context.Context, consume func(Connections) error) error {
	return stream(ctx, m, "/connections", consume)
}
func (m *Manager) StreamTraffic(ctx context.Context, consume func(Traffic) error) error {
	return stream(ctx, m, "/traffic", consume)
}
func (m *Manager) StreamLogs(ctx context.Context, consume func(Log) error) error {
	return stream(ctx, m, "/logs?format=structured&level=debug", consume)
}
