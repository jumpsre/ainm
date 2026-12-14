package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func tempInstall(t *testing.T) (installation, *[]string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc/systemd/system"), 0755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "source")
	if err := os.WriteFile(src, []byte("verified executable"), 0600); err != nil {
		t.Fatal(err)
	}
	var calls []string
	t.Setenv("PKEXEC_UID", "1001")
	return installation{root: root, euid: 0, owner: func(fs.FileInfo) uint32 { return 0 }, account: func(s string) (*user.User, error) {
		if s != "1001" {
			return nil, errors.New("unknown user")
		}
		return &user.User{Uid: s}, nil
	}, self: func() (*os.File, error) { return os.Open(src) }, systemctl: func(args ...string) error { calls = append(calls, strings.Join(args, " ")); return nil }, recovery: func() error { calls = append(calls, "restore"); return nil }}, &calls
}
func TestInstallIdentityAndPaths(t *testing.T) {
	for _, name := range []string{"nonroot", "root-user", "pkexec", "missing-account", "symlink", "parent-symlink", "file-symlink", "foreign-directory", "foreign-file", "hash", "empty-hash"} {
		t.Run(name, func(t *testing.T) {
			i, calls := tempInstall(t)
			args := []string{"--user", "1001"}
			must := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			switch name {
			case "nonroot":
				i.euid = 1001
			case "root-user":
				args[1] = "0"
				t.Setenv("PKEXEC_UID", "0")
			case "pkexec":
				t.Setenv("PKEXEC_UID", "1002")
			case "missing-account":
				args[1] = "1002"
				t.Setenv("PKEXEC_UID", "1002")
			case "hash":
				args = append(args, "--sha256", strings.Repeat("0", 64))
			case "empty-hash":
				args = append(args, "--sha256", "")
			case "symlink":
				must(os.Symlink(t.TempDir(), i.path("etc/ainm")))
			case "parent-symlink":
				must(os.Symlink(t.TempDir(), i.path("var")))
			case "file-symlink":
				must(os.Mkdir(i.path("etc/ainm"), 0755))
				must(os.Symlink("/dev/null", i.path("etc/ainm/helper.json")))
			case "foreign-directory", "foreign-file":
				must(os.Mkdir(i.path("etc/ainm"), 0755))
				must(os.WriteFile(i.path("etc/ainm/file"), nil, 0644))
				i.owner = func(f fs.FileInfo) uint32 {
					if name == "foreign-directory" && f.Name() == "ainm" || name == "foreign-file" && f.Name() == "file" {
						return 1001
					}
					return 0
				}
			}
			if i.install(args) == nil || len(*calls) > 0 {
				t.Fatal("unsafe installation accepted")
			}
		})
	}
}
func TestInstallUpgradeAndRecovery(t *testing.T) {
	i, calls := tempInstall(t)
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("verified executable")))
	opens := 0
	i.self = func() (*os.File, error) {
		opens++
		f, err := os.Open(i.path("source"))
		if err != nil {
			return nil, err
		}
		if err := os.Rename(i.path("source"), i.path("original")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(i.path("source"), []byte("replaced"), 0600); err != nil {
			t.Fatal(err)
		}
		return f, nil
	}
	if e := i.install([]string{"--user", "1001", "--sha256", hash}); e != nil {
		t.Fatal(e)
	}
	if opens != 1 || !slices.Equal(*calls, []string{"daemon-reload", "enable " + unitName, "restart " + unitName}) {
		t.Fatal(opens, *calls)
	}
	for path, mode := range map[string]fs.FileMode{"usr/lib/ainm/ainm-helper": 0755, "etc/ainm/helper.json": 0644, "var/lib/ainm": 0700, "etc/systemd/system/" + unitName: 0644} {
		f, e := os.Stat(i.path(path))
		if e != nil || f.Mode().Perm() != mode {
			t.Fatal(path, e)
		}
	}
	b, e := os.ReadFile(i.path("usr/lib/ainm/ainm-helper"))
	if e != nil || string(b) != "verified executable" {
		t.Fatal(string(b), e)
	}
	b, e = os.ReadFile(i.path("etc/ainm/helper.json"))
	var reg registration
	if e != nil || json.Unmarshal(b, &reg) != nil || reg.SHA256 != hash || reg.UID != 1001 || reg.Version != version || reg.InstalledAt.IsZero() {
		t.Fatal(reg, e)
	}
	i.self = func() (*os.File, error) { return os.Open(i.path("source")) }
	if e = i.install([]string{"--user", "1001"}); e != nil {
		t.Fatal(e)
	}
	b, _ = os.ReadFile(i.path("usr/lib/ainm/ainm-helper"))
	if string(b) != "replaced" {
		t.Fatal("upgrade failed")
	}
	recover := i.recovery
	i.recovery = func() error { return errors.New("rule removal failed") }
	*calls = nil
	if i.offline(true) == nil || !slices.Equal(*calls, []string{"stop " + unitName}) {
		t.Fatal(*calls)
	}
	if _, e = os.Stat(i.path("etc/ainm/helper.json")); e != nil {
		t.Fatal(e)
	}
	i.recovery = recover
	*calls = nil
	if e = i.offline(true); e != nil {
		t.Fatal(e)
	}
	if !slices.Equal(*calls, []string{"stop " + unitName, "restore", "disable " + unitName, "daemon-reload"}) {
		t.Fatal(*calls)
	}
	for _, path := range []string{"etc/ainm", "usr/lib/ainm", "var/lib/ainm", "etc/systemd/system/" + unitName} {
		if _, e := os.Lstat(i.path(path)); !os.IsNotExist(e) {
			t.Fatal(path, e)
		}
	}
}
func TestUnit(t *testing.T) {
	for _, line := range []string{"Type=simple", "Restart=on-failure", "RuntimeDirectory=ainm", "RuntimeDirectoryMode=0755", "StateDirectory=ainm", "StateDirectoryMode=0700", "UMask=0077", "ProtectSystem=strict", "ProtectHome=yes", "PrivateTmp=yes", "NoNewPrivileges=yes", "CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW", "DevicePolicy=closed", "DeviceAllow=/dev/net/tun rw", "ProtectKernelModules=yes", "ProtectControlGroups=yes", "RestrictNamespaces=yes", "LockPersonality=yes", "SystemCallArchitectures=native", "RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK", "SystemCallFilter=@system-service @network-io", "TasksMax=128", "MemoryMax=512M"} {
		if !bytes.Contains(unit, []byte("\n"+line+"\n")) {
			t.Error(line)
		}
	}
}
