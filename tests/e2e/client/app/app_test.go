//go:build stack && e2e

// Package app is the desktop client's end-to-end test (docs/plan/M3d-plan.md
// decision 4 and section 7, acceptance 5): the real program, built by
// stack.py with -tags stack,e2e, in the GNOME session of the client test
// machine, against the Docker stack on the development machine, operated
// as a user would through MyGo's automation plugin, by the element keys of
// docs/design/10-ui-ux.md section 3.11.
//
// TestApp uses u1 and changes it for good (its password, then the account
// is disabled). It changes the session's GNOME proxy settings and puts the
// program's secrets in the run's own credential store service; it restores
// the former and reads it back when it ends, and stack.py checks both once
// more afterwards.
package app

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jumpsre/ainm/tests/e2e/client/stackfix"
)

// Element keys of 10-ui-ux 3.11, as literal strings (the test does not
// import the program's packages).
const (
	keyLoginUser      = "login.user"
	keyLoginPassword  = "login.password"
	keyLoginRemember  = "login.remember"
	keyLoginSubmit    = "login.submit"
	keyLoginServer    = "login.server"
	keyServerApply    = "login.server.apply"
	keyTrustConfirm   = "trust.confirm"
	keyPasswordNow    = "password.current"
	keyPasswordNext   = "password.next"
	keyPasswordRepeat = "password.repeat"
	keyPasswordSubmit = "password.submit"
	keyConnect        = "console.connect"
	keyEgress         = "console.egress"
	keyPort           = "console.port"
	keySelector       = "console.selector"
	keySelectorItem   = "console.selector.item."
	keySwitchConfirm  = "switch.confirm"
	keyDiagRerun      = "diag.rerun"
	keyDiagVerdict    = "diag.verdict"
	keyHeaderVerdict  = "header.verdict"
	keyExportOpen     = "export.open"
	keyExportSave     = "export.save"
	keyBlockedTitle   = "blocked.title"
	keyBlockedLogout  = "blocked.logout"
	keyNav            = "nav."
)

// The verdicts of a completed check, in both languages (shell.verdict.*);
// "not checked" is not one.
var verdicts = []string{"Safe", "Not fully verified", "At risk", "安全", "未完成验证", "有风险"}

func TestApp(t *testing.T) {
	f := stackfix.Load(t)
	u := f.User(t, "u1")
	a, b := u.Allocation(t, "a"), u.Allocation(t, "b")
	if a.ExpectedEgress == b.ExpectedEgress {
		t.Fatalf("allocations a and b of u1 share the egress %s", a.ExpectedEgress)
	}
	for _, v := range []string{"AINM_KERNEL", "SSL_CERT_FILE"} {
		if os.Getenv(v) == "" {
			t.Fatalf("%s is not set: run through stack.py", v)
		}
	}
	secretService(t)
	dirsBefore := related(t)
	data := t.TempDir()
	export := filepath.Join(t.TempDir(), "report.json")
	newPassword := "E2e-" + randomHex(t, 8) + "-Pw9"
	secrets := map[string]string{u.Password: "initial password", newPassword: "new password"}

	p := start(t, data, export)

	// 1. The server under 高级选项, its keys confirmed by fingerprint;
	// sign in, remembered; the forced password change.
	t.Log("step 1: change the server, confirm its keys, sign in, change the password")
	nodes := p.waitFor("the sign-in page", time.Minute, func(ns []node) bool { _, ok := find(ns, keyLoginUser); return ok })
	if _, ok := find(nodes, keyLoginServer); !ok {
		advanced := node{}
		for _, n := range nodes {
			if n.Role == "disclosure" {
				advanced = n
			}
		}
		if advanced.ID == "" {
			t.Fatalf("no 高级选项 on the sign-in page:\n%s", dump(nodes))
		}
		p.pressNode(advanced)
	}
	p.fill(keyLoginServer, f.APIURL)
	p.press(keyServerApply)
	nodes = p.waitFor("the trust dialog", time.Minute, func(ns []node) bool { _, ok := find(ns, keyTrustConfirm); return ok })
	if len(f.SigningKeys) == 0 {
		t.Fatal("the fixture has no signing keys")
	}
	for _, k := range f.SigningKeys {
		fp := fingerprint(t, k.PublicKey)
		if fp != k.Fingerprint {
			t.Fatalf("key %s: the fingerprint of its public key is %s, the server says %s", k.KID, fp, k.Fingerprint)
		}
		lines := fingerprintLines(fp)
		if !anyLabel(nodes, k.KID) || !anyLabel(nodes, lines[0]) || !anyLabel(nodes, lines[1]) {
			t.Fatalf("the trust dialog does not show key %s as %q / %q:\n%s", k.KID, lines[0], lines[1], dump(nodes))
		}
	}
	p.press(keyTrustConfirm)
	host := strings.TrimPrefix(strings.TrimPrefix(f.APIURL, "http://"), "https://")
	nodes = p.waitFor("the confirmed server", time.Minute, func(ns []node) bool {
		_, dialog := find(ns, keyTrustConfirm)
		return !dialog && anyLabel(ns, strings.TrimRight(host, "/"))
	})
	p.fill(keyLoginUser, u.Username)
	p.fill(keyLoginPassword, u.Password)
	remember, ok := find(p.nodes(), keyLoginRemember)
	if !ok {
		t.Fatalf("no 记住登录 (is the credential store missing?):\n%s", dump(p.nodes()))
	}
	if !remember.has("checked") {
		p.press(keyLoginRemember)
		if n, _ := find(p.nodes(), keyLoginRemember); !n.has("checked") {
			t.Fatal("记住登录 did not become checked")
		}
	}
	p.press(keyLoginSubmit)
	p.waitKey(keyPasswordNow, time.Minute)
	p.fill(keyPasswordNow, u.Password)
	p.fill(keyPasswordNext, newPassword)
	p.fill(keyPasswordRepeat, newPassword)
	p.press(keyPasswordSubmit)
	p.waitKey(keyConnect, time.Minute)

	// 2. A manual proxy of sentinel values, then connect: the egress the
	// window shows is the probe's through the local port, and GNOME's
	// proxy points at that port.
	t.Log("step 2: sentinel proxy, connect, egress and system proxy")
	sentinelKeys := sentinel(t)
	p.press(keyConnect)
	address := p.connected(a.ExpectedEgress)
	if got := egressVia(t, address, f.ProbeURL); got != a.ExpectedEgress {
		t.Fatalf("the probe through %s answers %s; the window shows %s", address, got, a.ExpectedEgress)
	}
	expectApplied(t, portOf(t, address))
	var nodeInfo nodeSecrets
	readKernelConfigs(t, data, &nodeInfo)
	for v, what := range nodeInfo.strings {
		secrets[v] = what
	}
	account, refresh := secretEnding(t, "/refresh")
	secrets[refresh] = "refresh token"
	installID := strings.TrimSuffix(account, "/refresh")

	// 3. Every check again, the verdict readable; export the report and
	// scan it.
	t.Log("step 3: diagnostics and the exported report")
	p.press(keyNav + "diagnostics")
	p.press(keyDiagRerun)
	nodes = p.waitFor("the checks' verdict", 2*time.Minute, func(ns []node) bool {
		rerun, ok := find(ns, keyDiagRerun)
		v, has := find(ns, keyDiagVerdict)
		return ok && !rerun.has("disabled") && has && endsWithAny(v.Label, verdicts)
	})
	verdict, _ := find(nodes, keyDiagVerdict)
	header, ok := find(nodes, keyHeaderVerdict)
	if !ok || !strings.HasSuffix(verdict.Label, header.Label) {
		t.Fatalf("the header's verdict %q is not the page's %q", header.Label, verdict.Label)
	}
	t.Logf("verdict: %s", verdict.Label)
	p.press(keyNav + "logs")
	p.press(keyExportOpen)
	p.press(keyExportSave)
	deadline := time.Now().Add(time.Minute)
	for {
		if info, err := os.Stat(export); err == nil && info.Size() > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no report was written to %s:\n%s", export, dump(p.nodes()))
		}
		time.Sleep(300 * time.Millisecond)
	}
	time.Sleep(time.Second) // the file is written in one call; let it finish
	scanExport(t, export, secrets, nodeInfo.ports)
	if raw, _ := os.ReadFile(export); !strings.Contains(string(raw), a.ExpectedEgress) {
		t.Errorf("the exported report does not mention the connection's egress %s", a.ExpectedEgress)
	}

	// 4. Switch through the confirmation: the egress changes. Disconnect:
	// every key is the sentinel's again.
	t.Log("step 4: switch, disconnect, the sentinel values back")
	p.press(keyNav + "console")
	p.press(keySelector)
	p.press(keySelectorItem + b.ID)
	p.press(keySwitchConfirm)
	address = p.connected(b.ExpectedEgress)
	if got := egressVia(t, address, f.ProbeURL); got != b.ExpectedEgress {
		t.Fatalf("after the switch the probe answers %s, want %s", got, b.ExpectedEgress)
	}
	p.press(keyConnect)
	p.disconnected()
	expectRestored(t, "after disconnecting", sentinelKeys)

	// 5. Connect again and SIGTERM: the program and its kernel end, the
	// proxy is back; started again, it is still signed in.
	t.Log("step 5: connect, SIGTERM, restart signed in")
	p.press(keyConnect)
	address = p.connected(b.ExpectedEgress)
	expectApplied(t, portOf(t, address))
	if processesUnder(data) == "" {
		t.Fatalf("no kernel process runs under the data directory %s", data)
	}
	if err := p.terminate(); err != nil {
		t.Fatalf("the program ended with %v after SIGTERM\n%s", err, p.output())
	}
	time.Sleep(time.Second)
	if left := processesUnder(data); left != "" {
		t.Fatalf("left running after SIGTERM: %s", left)
	}
	expectRestored(t, "after SIGTERM", sentinelKeys)
	p = start(t, data, export)
	nodes = p.waitFor("the console after the restart", time.Minute, func(ns []node) bool { _, ok := find(ns, keyConnect); return ok })
	if _, ok := find(nodes, keyLoginUser); ok {
		t.Fatal("the restarted program shows the sign-in page: the session was not remembered")
	}

	// 6. Disabled by an administrator, with a reason: the full page shows it.
	t.Log("step 6: the account disabled")
	reason := "e2e reason " + randomHex(t, 4)
	f.AdminClient().DisableUser(t, u.ID, reason)
	p.waitFor("the full page with the reason", 2*time.Minute, func(ns []node) bool {
		_, ok := find(ns, keyBlockedTitle)
		return ok && anyLabel(ns, reason)
	})

	// 7. Sign out: only the device key is left in the credential store.
	t.Log("step 7: sign out")
	p.press(keyBlockedLogout)
	p.waitKey(keyLoginUser, time.Minute)
	if got := secretAccounts(t); len(got) != 1 || got[0] != installID+"/device" {
		t.Fatalf("after signing out the credential store holds %v, want only %s/device", got, installID)
	}
	if err := p.terminate(); err != nil {
		t.Fatalf("the program ended with %v after SIGTERM\n%s", err, p.output())
	}
	if left := processesUnder(data); left != "" {
		t.Fatalf("left running: %s", left)
	}
	expectRestored(t, "at the end", sentinelKeys)

	// Nothing of the program's in the user's own directories.
	after := related(t)
	for path, was := range dirsBefore {
		if after[path] != was {
			t.Errorf("%s changed: %q -> %q", path, was, after[path])
		}
	}
	for path := range after {
		if _, ok := dirsBefore[path]; !ok {
			t.Errorf("%s appeared", path)
		}
	}
}

// connected waits for the console to show a connection with the egress
// and returns the local port's address.
func (p *program) connected(egress string) string {
	p.t.Helper()
	nodes := p.waitFor("connected with egress "+egress, 2*time.Minute, func(ns []node) bool {
		e, ok1 := find(ns, keyEgress)
		port, ok2 := find(ns, keyPort)
		return ok1 && ok2 && e.Label == egress && strings.Contains(port.Label, ":")
	})
	port, _ := find(nodes, keyPort)
	return port.Label
}

func (p *program) disconnected() {
	p.t.Helper()
	p.waitFor("disconnected", time.Minute, func(ns []node) bool {
		port, ok := find(ns, keyPort)
		c, ok2 := find(ns, keyConnect)
		return ok && ok2 && !strings.Contains(port.Label, ":") && !c.has("disabled")
	})
}

func portOf(t *testing.T, address string) int {
	t.Helper()
	i := strings.LastIndex(address, ":")
	n, err := strconv.Atoi(address[i+1:])
	if i < 0 || err != nil || !strings.HasPrefix(address, "127.0.0.1:") {
		t.Fatalf("the window shows the local port as %q", address)
	}
	return n
}

// fingerprint is the SHA-256 of the raw public key, lowercase hex.
func fingerprint(t *testing.T, publicKey string) string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(publicKey, "="))
	if err != nil {
		if raw, err = base64.StdEncoding.DecodeString(publicKey); err != nil {
			t.Fatalf("public key %q: %v", publicKey, err)
		}
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// fingerprintLines groups a fingerprint as the trust dialog shows it: two
// lines of groups of four (10-ui-ux 3.4).
func fingerprintLines(fp string) [2]string {
	var groups []string
	for i := 0; i < len(fp); i += 4 {
		groups = append(groups, fp[i:min(i+4, len(fp))])
	}
	half := (len(groups) + 1) / 2
	return [2]string{strings.Join(groups[:half], " "), strings.Join(groups[half:], " ")}
}

func endsWithAny(s string, suffixes []string) bool {
	for _, x := range suffixes {
		if strings.HasSuffix(s, x) {
			return true
		}
	}
	return false
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
