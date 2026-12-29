package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"log/syslog"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed ainm-helper.service
var unit []byte

const unitName = "ainm-helper.service"

type registration struct {
	UID         uint32    `json:"uid"`
	Version     string    `json:"version"`
	SHA256      string    `json:"sha256"`
	InstalledAt time.Time `json:"installed_at"`
}
type installation struct {
	root      string
	euid      int
	owner     func(fs.FileInfo) uint32
	account   func(string) (*user.User, error)
	self      func() (*os.File, error)
	systemctl func(...string) error
	recovery  func() error
}

func systemctl(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	b, e := exec.CommandContext(ctx, "/usr/bin/systemctl", args...).CombinedOutput()
	if e != nil {
		return fmt.Errorf("systemctl %s: %w (%s)", args[0], e, bytes.TrimSpace(b))
	}
	return nil
}

var hostSystemctl = systemctl
var hostNetwork = func() network { return &linuxNetwork{resolvedLink{run: runDNSCommand}} }

func systemInstallation() installation {
	return installation{root: "/", euid: os.Geteuid(), owner: func(i fs.FileInfo) uint32 { return i.Sys().(*syscall.Stat_t).Uid }, account: user.LookupId, self: func() (*os.File, error) { return os.Open("/proc/self/exe") }, systemctl: hostSystemctl, recovery: func() error { return recoverState("/var/lib/ainm", hostNetwork()) }}
}
func (i installation) path(s string) string { return filepath.Join(i.root, s) }
func (i installation) verify(path string, info fs.FileInfo) error {
	if info.Mode()&fs.ModeSymlink != 0 || i.owner(info) != 0 || (info.Mode()&fs.ModeSocket == 0 && info.Mode().Perm()&0022 != 0) {
		return fmt.Errorf("unsafe ownership or mode: %s", path)
	}
	return nil
}
func (i installation) check() error {
	if i.euid != 0 {
		return errors.New("root required")
	}
	for _, rel := range []string{"usr/lib/ainm", "etc/ainm", "var/lib/ainm", "etc/systemd/system/" + unitName} {
		path := i.path(rel)
		// Walk from the trusted root. Never descend through an unchecked parent.
		ancestor := i.root
		for _, part := range strings.Split(filepath.Dir(rel), "/") {
			ancestor = filepath.Join(ancestor, part)
			info, err := os.Lstat(ancestor)
			if os.IsNotExist(err) {
				break
			}
			if err != nil {
				return err
			}
			if err = i.verify(ancestor, info); err != nil {
				return err
			}
			if !info.IsDir() {
				return fmt.Errorf("expected directory: %s", ancestor)
			}
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if err := i.verify(path, info); err != nil {
			return err
		}
		if strings.HasSuffix(path, unitName) {
			if !info.Mode().IsRegular() {
				return errors.New("invalid service file")
			}
			continue
		}
		if !info.IsDir() {
			return fmt.Errorf("expected directory: %s", path)
		}
		if err := filepath.Walk(path, func(p string, f fs.FileInfo, e error) error {
			if os.IsNotExist(e) {
				return nil
			}
			if e != nil {
				return e
			}
			return i.verify(p, f)
		}); err != nil {
			return err
		}
	}
	return nil
}
func atomicFile(path string, mode fs.FileMode, src io.Reader) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".ainm-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, src)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func (i installation) install(args []string) error {
	flags := flag.NewFlagSet("install", flag.ContinueOnError)
	u := flags.String("user", "", "registered UID")
	digest := flags.String("sha256", "", "expected SHA-256")
	if err := flags.Parse(args); err != nil {
		return err
	}
	uid, err := strconv.ParseUint(*u, 10, 32)
	if err != nil || uid == 0 || flags.NArg() != 0 {
		return errors.New("invalid install arguments")
	}
	if pk, ok := os.LookupEnv("PKEXEC_UID"); ok {
		n, e := strconv.ParseUint(pk, 10, 32)
		if e != nil || n != uid {
			return errors.New("registered user differs from PKEXEC_UID")
		}
	}
	if err := i.check(); err != nil {
		return err
	}
	if _, err := i.account(strconv.FormatUint(uid, 10)); err != nil {
		return errors.New("registered account not found")
	}
	f, err := i.self()
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	hash := fmt.Sprintf("%x", h.Sum(nil))
	var hasDigest bool
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "sha256" {
			hasDigest = true
		}
	})
	if hasDigest && !strings.EqualFold(*digest, hash) {
		return errors.New("helper SHA-256 mismatch")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	for _, d := range []struct {
		path string
		mode fs.FileMode
	}{{"usr/lib/ainm", 0755}, {"etc/ainm", 0755}, {"var/lib/ainm", 0700}} {
		path := i.path(d.path)
		if err = os.MkdirAll(path, d.mode); err != nil {
			return err
		}
		if err = os.Chmod(path, d.mode); err != nil {
			return err
		}
	}
	if err = atomicFile(i.path("usr/lib/ainm/ainm-helper"), 0755, f); err != nil {
		return err
	}
	data, err := json.Marshal(registration{uint32(uid), version, hash, time.Now().UTC()})
	if err != nil {
		return err
	}
	if err = atomicFile(i.path("etc/ainm/helper.json"), 0644, bytes.NewReader(data)); err != nil {
		return err
	}
	if err = atomicFile(i.path("etc/systemd/system/"+unitName), 0644, bytes.NewReader(unit)); err != nil {
		return err
	}
	if err = i.systemctl("daemon-reload"); err != nil {
		return err
	}
	if err = i.systemctl("enable", unitName); err != nil {
		return err
	}
	return i.systemctl("restart", unitName)
}
func (i installation) offline(uninstall bool) error {
	if err := i.check(); err != nil {
		return err
	}
	_, err := os.Lstat(i.path("etc/systemd/system/" + unitName))
	installed := err == nil
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if installed {
		if err := i.systemctl("stop", unitName); err != nil {
			return err
		}
	}
	if err := i.recovery(); err != nil {
		return err
	}
	if !uninstall {
		if installed {
			return i.systemctl("start", unitName)
		}
		return nil
	}
	if installed {
		if err := i.systemctl("disable", unitName); err != nil {
			return err
		}
		if err := os.Remove(i.path("etc/systemd/system/" + unitName)); err != nil {
			return err
		}
	}
	for _, p := range []string{"usr/lib/ainm", "etc/ainm", "var/lib/ainm"} {
		if err := os.RemoveAll(i.path(p)); err != nil {
			return err
		}
	}
	if installed {
		return i.systemctl("daemon-reload")
	}
	return nil
}
func command(args []string) error {
	i := systemInstallation()
	if i.euid != 0 {
		return errors.New("root required")
	}
	if len(args) == 0 || len(args) == 1 && args[0] == "serve" {
		return serveInstalled(i)
	}
	switch args[0] {
	case "install":
		return i.install(args[1:])
	case "restore", "uninstall":
		if len(args) == 1 {
			return i.offline(args[0] == "uninstall")
		}
	}
	return errors.New("expected serve, install, restore or uninstall")
}
func main() {
	args := os.Args[1:]
	name := "serve"
	if len(args) > 0 {
		name = args[0]
	}
	err := command(args)
	message := "ainm-helper " + name + " completed"
	if err != nil {
		message = "ainm-helper failed: " + err.Error()
	}
	if w, e := syslog.New(syslog.LOG_NOTICE|syslog.LOG_DAEMON, "ainm-helper"); e == nil {
		_ = w.Notice(message)
		_ = w.Close()
	}
	log.Print(message)
	if err != nil {
		os.Exit(1)
	}
}
