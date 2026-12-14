package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jumpsre/ainm/packages/mihomo"
)

// Bundled verbatim so validation is independent of the installation directory.
// TestContractCopy checks this against the authoritative version.
//
//go:embed helper-ipc.schema.json
var contract []byte

type object = map[string]any
type shape struct {
	Type, Ref, Format, Pattern                                 string
	Properties                                                 map[string]*shape
	Required, Enum                                             []string
	Items                                                      *shape
	MinItems, MaxItems, MinLength, MaxLength, Minimum, Maximum int
	regex                                                      *regexp.Regexp
}

func (s *shape) UnmarshalJSON(b []byte) error {
	type plain shape
	var wire struct {
		*plain
		Reference string `json:"$ref"`
	}
	wire.plain = (*plain)(s)
	if err := json.Unmarshal(b, &wire); err != nil {
		return err
	}
	s.Ref = strings.TrimPrefix(wire.Reference, "#/$defs/")
	if s.Pattern != "" {
		s.regex = regexp.MustCompile(s.Pattern)
	}
	return nil
}

var defs = func() map[string]*shape {
	var schema struct {
		Defs map[string]*shape `json:"$defs"`
	}
	if err := json.Unmarshal(contract, &schema); err != nil {
		panic(err)
	}
	return schema.Defs
}()
var uuid = regexp.MustCompile("^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$")

// Evaluate the constraints used by parameter and projected result definitions.
// The request's conditional schemas are dispatched by operation below.
func (s *shape) accepts(v any) bool {
	if s.Ref != "" {
		return defs[s.Ref].accepts(v)
	}
	if len(s.Enum) > 0 {
		for _, x := range s.Enum {
			if str, ok := v.(string); ok && str == x {
				return true
			}
		}
		return false
	}
	switch s.Type {
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			return false
		}
		for _, k := range s.Required {
			if _, ok := m[k]; !ok {
				return false
			}
		}
		for k, val := range m {
			p := s.Properties[k]
			if p == nil || !p.accepts(val) {
				return false
			}
		}
	case "array":
		a, ok := v.([]any)
		if !ok || len(a) < s.MinItems || (s.MaxItems > 0 && len(a) > s.MaxItems) {
			return false
		}
		for _, val := range a {
			if !s.Items.accepts(val) {
				return false
			}
		}
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		// Normalize integral decimals and exponents before decoding into Go ints.
		if _, ok := integer(n); !ok {
			return false
		}
		i, _ := integer(n)
		return i.Cmp(big.NewInt(int64(s.Minimum))) >= 0 && (s.Maximum == 0 || i.Cmp(big.NewInt(int64(s.Maximum))) <= 0)
	case "string":
		str, ok := v.(string)
		if !ok {
			return false
		}
		n := utf8.RuneCountInString(str)
		if n < s.MinLength || (s.MaxLength > 0 && n > s.MaxLength) || (s.regex != nil && !s.regex.MatchString(str)) {
			return false
		}
		switch s.Format {
		case "uuid":
			return uuid.MatchString(str)
		case "date-time":
			_, err := time.Parse(time.RFC3339Nano, str)
			return err == nil
		}
	default:
		return false
	}
	return true
}
func integer(n json.Number) (*big.Int, bool) {
	// Bound exponent expansion before parsing untrusted input.
	if len(n) > 32 {
		return nil, false
	}
	if _, exp, ok := strings.Cut(strings.ToLower(n.String()), "e"); ok {
		e, ok := new(big.Int).SetString(exp, 10)
		if !ok || e.BitLen() > 7 {
			return nil, false
		}
	}
	r, ok := new(big.Rat).SetString(n.String())
	if !ok || !r.IsInt() {
		return nil, false
	}
	return r.Num(), true
}

type params struct {
	Allocations    []mihomo.Allocation
	Selected, Mode string
	IPv6           bool
	DNS            mihomo.DNS
	Rules          []mihomo.Rule
	APIHosts       []string `json:"api_hosts"`
	ProbeHost      string   `json:"probe_host"`
	ProbePort      int      `json:"probe_port"`
	Allocation     string   `json:"allocation_id"`
	Timeout        int      `json:"timeout_ms"`
	ID, Name       string
	After          json.Number
}
type request struct {
	id, op string
	p      params
}

var invalid = errors.New("invalid request")

func parseRequest(b []byte) (r request, err error) {
	if !utf8.Valid(b) {
		return r, invalid
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var m object
	if err := dec.Decode(&m); err != nil {
		return r, invalid
	}
	if id, ok := m["id"].(string); ok && defs["RequestID"].accepts(id) {
		r.id = id
	}
	if r.id == "" || dec.Decode(new(any)) != io.EOF {
		return r, invalid
	}
	for key := range m {
		if key != "id" && key != "op" && key != "params" {
			return r, invalid
		}
	}
	r.op, _ = m["op"].(string)
	if !defs["Request"].Properties["op"].accepts(r.op) {
		return r, invalid
	}
	p, has := m["params"]
	switch r.op {
	case "Status", "StopCore", "RestoreNetwork", "Traffic", "Connections":
		if has && !defs["Empty"].accepts(p) {
			return r, invalid
		}
		return r, nil
	case "CloseConnections":
		if !has {
			return r, nil
		}
	}
	if !defs[r.op+"Params"].accepts(p) {
		return r, invalid
	}
	normalizeNumbers(p)
	b, _ = json.Marshal(p)
	if err = json.Unmarshal(b, &r.p); err != nil {
		return r, invalid
	}
	if r.op == "StartCore" && !r.p.includes(r.p.Selected) {
		return r, invalid
	}
	return r, nil
}
func normalizeNumbers(v any) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if n, ok := val.(json.Number); ok {
				i, _ := integer(n)
				x[k] = json.Number(i.String())
			} else {
				normalizeNumbers(val)
			}
		}
	case []any:
		for _, val := range x {
			normalizeNumbers(val)
		}
	}
}
func (p params) includes(id string) bool {
	for _, a := range p.Allocations {
		if a.ID == id {
			return true
		}
	}
	return false
}

type fault struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

var (
	bad         = &fault{"bad_request", "Request does not match the configuration whitelist or IPC contract."}
	unavailable = &fault{"not_available", "Operation unavailable."}
	busy        = &fault{"busy", "Operation in progress or rate limit reached."}
	coreFailed  = &fault{"core_failed", "Kernel configuration or readiness check failed."}
	internal    = &fault{"internal", "Helper operation failed."}
)

type response struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Result any    `json:"result,omitempty"`
	Error  *fault `json:"error,omitempty"`
}
