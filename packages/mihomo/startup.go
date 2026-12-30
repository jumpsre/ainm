package mihomo

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
)

// Only retain fixed fragments from the pinned kernel. Even parse errors can
// quote arbitrary parts of a node (including escaped credentials and keys).
// Never copy dynamic fields, access logs or unstructured stderr into errors.
var startupMessages = []string{
	"Start initial configuration in progress", "Initial configuration complete",
	"Initial configuration error", "Parse config error", "Initial configuration directory error",
	"test failed", "unsupported cipher", "unsupported method", "invalid key size",
	"RESTful API unix listening", "RESTful API pipe listening",
	"External controller unix listen error", "External controller pipe listen error",
	"Start Mixed(http+socks) server error", "Mixed(http+socks) proxy listening",
	"Start DNS server error", "Start DNS server(TCP) error", "Start DNS server(UDP) error",
	"DNS server(TCP) listening", "DNS server(UDP) listening",
	"Start TUN listening error", "TUN adapter listening",
	"Start initial provider", "Start initial compatible provider",
	"address already in use", "permission denied", "operation not permitted",
	"no such file or directory", "panic:", "fatal error:",
}

type startupOutput struct {
	mu       sync.Mutex
	partial  []byte
	lines    []string
	finished bool
}

// os/exec sends both streams to the same writer. Keep draining after
// startup, without processing or retaining any subsequent traffic.
func (s *startupOutput) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(p)
	for !s.finished && len(p) > 0 {
		line, rest, complete := bytes.Cut(p, []byte{'\n'})
		s.partial = append(s.partial, line[:min(len(line), 4096-len(s.partial))]...)
		if complete {
			s.record()
		}
		p = rest
	}
	return n, nil
}

func (s *startupOutput) record() {
	line := string(s.partial)
	clear(s.partial)
	s.partial = s.partial[:0]
	if strings.Contains(line, "level=debug") || strings.Contains(line, "level=trace") {
		return
	}
	var parts []string
	for _, msg := range startupMessages {
		if strings.Contains(line, msg) {
			parts = append(parts, msg)
		}
	}
	if len(parts) != 0 {
		if len(s.lines) == 32 {
			s.lines = s.lines[1:]
		}
		s.lines = append(s.lines, strings.Join(parts, " / "))
	}
}

func (s *startupOutput) finish(err error) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finished = true
	s.record()
	s.partial = nil
	output := strings.Join(s.lines, "\n")
	if err != nil && output != "" {
		err = fmt.Errorf("%w\nmihomo startup:\n%s", err, output)
	}
	return output, err
}
