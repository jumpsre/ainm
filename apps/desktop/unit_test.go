package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestThroughput(t *testing.T) {
	var th throughput
	at := time.Unix(100, 0)
	th.add(counters{rx: 1000, tx: 500}, at)
	if th.ready {
		t.Fatal("a rate after one sample")
	}
	th.add(counters{rx: 3000, tx: 1500}, at.Add(2*time.Second))
	if !th.ready || th.down != 1000 || th.up != 500 {
		t.Fatalf("down %v up %v ready %v, want 1000 500 true", th.down, th.up, th.ready)
	}
	if len(th.hist) != 1 || th.hist[0] != 1500 {
		t.Fatalf("history %v, want [1500]", th.hist)
	}

	// Counters that go backwards are an interface reset, not a spike.
	th.add(counters{rx: 10, tx: 10}, at.Add(3*time.Second))
	if th.ready || len(th.hist) != 1 {
		t.Errorf("a counter reset left a rate on show: ready %v, history %v", th.ready, th.hist)
	}
	th.add(counters{rx: 110, tx: 10}, at.Add(4*time.Second))
	if !th.ready || th.down != 100 || th.up != 0 {
		t.Errorf("after the reset: ready %v down %v up %v, want true 100 0", th.ready, th.down, th.up)
	}

	// A failed read leaves no rate, and the next sample does not bridge the gap.
	th.fail(errors.New("boom"))
	if th.ready || th.err == nil {
		t.Errorf("after a failed read: ready %v err %v", th.ready, th.err)
	}
	th.add(counters{rx: 5000, tx: 10}, at.Add(60*time.Second))
	if th.ready || th.err != nil {
		t.Errorf("first sample after a failure: ready %v err %v, want false nil", th.ready, th.err)
	}
	th.add(counters{rx: 5100, tx: 10}, at.Add(61*time.Second))
	if !th.ready || th.down != 100 {
		t.Errorf("second sample after a failure: ready %v down %v, want true 100", th.ready, th.down)
	}

	for i := 0; i < 2*historyLen; i++ {
		th.add(counters{rx: 5100 + uint64(i+1)*10, tx: 10}, at.Add(time.Duration(62+i)*time.Second))
	}
	if len(th.hist) != historyLen {
		t.Errorf("history holds %d samples, want %d", len(th.hist), historyLen)
	}
}

func TestFormat(t *testing.T) {
	for bps, want := range map[float64]string{0: "0 B/s", 1023: "1023 B/s", 1024: "1.0 KB/s", 1536: "1.5 KB/s", 5 << 20: "5.0 MB/s", 3 << 30: "3.0 GB/s", 1 << 42: "4096.0 GB/s"} {
		if got := formatRate(bps); got != want {
			t.Errorf("formatRate(%v) = %q, want %q", bps, got, want)
		}
	}
	for d, want := range map[time.Duration]string{0: "00:00:00", 61 * time.Second: "00:01:01", 3*time.Hour + 2*time.Minute + 7*time.Second: "03:02:07", -time.Second: "00:00:00"} {
		if got := formatDuration(d); got != want {
			t.Errorf("formatDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestDemoMachine(t *testing.T) {
	var m demoMachine
	now := time.Unix(0, 0)
	m.press(now)
	m.advance(now.Add(demoConnectDelay - time.Millisecond))
	if m.state != stateConnecting {
		t.Fatalf("state %d before the delay, want connecting", m.state)
	}
	if d := m.pending(now); d != demoConnectDelay {
		t.Errorf("pending %v, want %v", d, demoConnectDelay)
	}
	m.advance(now.Add(demoConnectDelay))
	m.advance(now.Add(demoConnectDelay)) // idempotent
	if m.state != stateConnected || !m.since.Equal(now.Add(demoConnectDelay)) {
		t.Fatalf("state %d since %v", m.state, m.since)
	}
	later := now.Add(time.Minute)
	m.press(later)
	m.press(later) // pressing while disconnecting does nothing
	if m.state != stateDisconnecting {
		t.Fatalf("state %d, want disconnecting", m.state)
	}
	m.advance(later.Add(demoDisconnectDelay))
	if m.state != stateDisconnected || m.pending(later) != 0 {
		t.Fatalf("state %d, want disconnected", m.state)
	}
}

// Every message exists in both languages, so no key shows through.
func TestMessagesComplete(t *testing.T) {
	for key := range messages[langEN] {
		if _, ok := messages[langZH][key]; !ok {
			t.Errorf("%q has no Chinese message", key)
		}
	}
	for key := range messages[langZH] {
		if _, ok := messages[langEN][key]; !ok {
			t.Errorf("%q has no English message", key)
		}
	}
	if tr(langZH, "no.such.key") != "no.such.key" {
		t.Error("a missing key is not shown as the key")
	}
	for locale, want := range map[string]string{"zh-Hans": langZH, "zh-CN": langZH, "ZH-tw": langZH, "en-US": langEN, "fr": langEN, "": langEN} {
		if got := resolveLang(locale); got != want {
			t.Errorf("resolveLang(%q) = %q, want %q", locale, got, want)
		}
	}
}

func TestIsSmokeTest(t *testing.T) {
	if !isSmokeTest([]string{"app", smokeFlag}) || !isSmokeTest([]string{"app", "-x", smokeFlag}) {
		t.Error("the flag is not recognized")
	}
	if isSmokeTest([]string{"app"}) || isSmokeTest([]string{smokeFlag}) || isSmokeTest([]string{"app", "--devkit-smoke"}) {
		t.Error("the self-check is enabled without its flag")
	}
}

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func goodCounters() (counters, error) { return counters{rx: 1, tx: 1}, nil }

func trayOK() error { return nil }

// The marker carries the runner's token, and only a passing check writes it.
func TestFinishSmoke(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ready.json")
	e := env(map[string]string{"DEVKIT_SMOKE_TOKEN": "tok-123", "DEVKIT_SMOKE_READY": path})

	if code := finishSmoke(e, goodCounters, trayOK); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["token"] != "tok-123" || got["status"] != "ready" {
		t.Errorf("marker %s", data)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
			t.Errorf("marker mode %v, want 0600", fi.Mode().Perm())
		}
	}

	// An unsupported platform is an honest answer, not a failure.
	path2 := filepath.Join(t.TempDir(), "ready.json")
	e2 := env(map[string]string{"DEVKIT_SMOKE_TOKEN": "t", "DEVKIT_SMOKE_READY": path2})
	if code := finishSmoke(e2, func() (counters, error) { return counters{}, errCountersUnsupported }, trayOK); code != 0 {
		t.Errorf("exit code %d on an unsupported platform, want 0", code)
	}

	// A machine without a tray is reported, not failed.
	path3 := filepath.Join(t.TempDir(), "ready.json")
	e3 := env(map[string]string{"DEVKIT_SMOKE_TOKEN": "t", "DEVKIT_SMOKE_READY": path3})
	noTray := func() error { return fmt.Errorf("no tray here: %w", errors.ErrUnsupported) }
	if code := finishSmoke(e3, goodCounters, noTray); code != 0 {
		t.Errorf("exit code %d without a tray, want 0", code)
	}
	if _, err := os.Stat(path3); err != nil {
		t.Errorf("no marker without a tray: %v", err)
	}

	// Nor is a tray that could not be created for another reason.
	path4 := filepath.Join(t.TempDir(), "ready.json")
	e4 := env(map[string]string{"DEVKIT_SMOKE_TOKEN": "t", "DEVKIT_SMOKE_READY": path4})
	if code := finishSmoke(e4, goodCounters, func() error { return errors.New("tray broke") }); code != 0 {
		t.Errorf("exit code %d with a broken tray, want 0", code)
	}
}

func TestFinishSmokeFailures(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ready.json")
	cases := map[string]struct {
		env  map[string]string
		read func() (counters, error)
		tray func() error
	}{
		"no token":         {map[string]string{"DEVKIT_SMOKE_READY": path}, goodCounters, trayOK},
		"no path":          {map[string]string{"DEVKIT_SMOKE_TOKEN": "t"}, goodCounters, trayOK},
		"self-check fails": {map[string]string{"DEVKIT_SMOKE_TOKEN": "t", "DEVKIT_SMOKE_READY": path}, func() (counters, error) { return counters{}, errors.New("boom") }, trayOK},
		"unwritable":       {map[string]string{"DEVKIT_SMOKE_TOKEN": "t", "DEVKIT_SMOKE_READY": filepath.Join(dir, "missing", "ready.json")}, goodCounters, trayOK},
	}
	for name, c := range cases {
		if code := finishSmoke(env(c.env), c.read, c.tray); code == 0 {
			t.Errorf("%s: exit code 0, want non-zero", name)
		}
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s: a marker was written", name)
		}
	}
}

// The source holds no invented addresses or rates: what the window shows
// comes from the counters or from the messages.
func TestNoHardcodedNetworkData(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(src), "\n") {
			if ipv4.MatchString(line) || strings.Contains(line, "MB/s\"") && !strings.Contains(line, "units") {
				t.Errorf("%s: literal network data: %s", f, strings.TrimSpace(line))
			}
		}
	}
}

var ipv4 = regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`)
