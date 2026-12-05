package sysproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

type networkSetup struct{}

func detectBackend() string { return "networksetup" }
func backendFor(name string) (driver, error) {
	if name == "networksetup" {
		return networkSetup{}, nil
	}
	return nil, ErrUnsupported
}

func services(ctx context.Context) (map[string]bool, []string, error) {
	out, err := command(ctx, "networksetup", "-listallnetworkservices")
	if err != nil {
		return nil, nil, err
	}
	all := map[string]bool{}
	var enabled []string
	for _, line := range strings.Split(out, "\n") {
		if line == "" || strings.HasPrefix(line, "An asterisk (*)") {
			continue
		}
		name := strings.TrimPrefix(line, "*")
		all[name] = true
		if name == line {
			enabled = append(enabled, name)
		}
	}
	return all, enabled, nil
}
func (networkSetup) targets(ctx context.Context) ([]string, error) {
	_, list, err := services(ctx)
	return list, err
}
func fields(out string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok {
			m[k] = strings.TrimSpace(v)
		}
	}
	return m
}
func toggle(s string) (Value, error) {
	switch strings.ToLower(s) {
	case "yes", "on", "1":
		return value("on"), nil
	case "no", "off", "0":
		return value("off"), nil
	}
	return Value{}, errors.New("unexpected networksetup state")
}

var macOptions = map[string]string{"http": "webproxy", "https": "securewebproxy", "socks": "socksfirewallproxy"}

func (networkSetup) read(ctx context.Context, name string) (Settings, error) {
	all, _, err := services(ctx)
	if err != nil {
		return nil, err
	}
	if !all[name] {
		return nil, errMissing
	}
	s := Settings{}
	get := func(option string) (string, error) { return command(ctx, "networksetup", "-get"+option, name) }
	for _, proto := range protocols {
		out, err := get(macOptions[proto])
		if err != nil {
			return nil, err
		}
		f := fields(out)
		auth, err := toggle(f["Authenticated Proxy Enabled"])
		if err != nil {
			return nil, err
		}
		if auth.Text == "on" {
			return nil, errAuthenticated
		}
		state, err := toggle(f["Enabled"])
		if err != nil {
			return nil, err
		}
		host, h := f["Server"]
		port, p := f["Port"]
		if !h || !p {
			return nil, errors.New("missing networksetup endpoint")
		}
		s[proto+".enabled"] = state
		s[proto+".host"] = value(host)
		s[proto+".port"] = value(port)
	}
	for _, opt := range []struct{ key, cmd, field string }{{"pac", "autoproxyurl", "Enabled"}, {"discovery", "proxyautodiscovery", "Auto Proxy Discovery"}} {
		out, err := get(opt.cmd)
		if err != nil {
			return nil, err
		}
		s[opt.key], err = toggle(fields(out)[opt.field])
		if err != nil {
			return nil, err
		}
	}
	bypass, err := get("proxybypassdomains")
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(bypass, "There aren't any bypass domains set on ") {
		bypass = ""
	}
	s["bypass"] = value(bypass)
	return s, nil
}
func (networkSetup) write(ctx context.Context, name string, now, changes Settings) error {
	set := func(opt string, args ...string) error {
		var stderr bytes.Buffer
		out, err := commandWith(ctx, "networksetup", func(cmd *exec.Cmd) { cmd.Stderr = &stderr }, append([]string{"-set" + opt, name}, args...)...)
		if err != nil {
			return err
		}
		if strings.Contains(out, "** Error") || strings.Contains(stderr.String(), "** Error") {
			return fmt.Errorf("networksetup rejected %s", opt)
		}
		return nil
	}
	for _, proto := range protocols {
		opt := macOptions[proto]
		host, h := changes[proto+".host"]
		port, p := changes[proto+".port"]
		enabled, e := changes[proto+".enabled"]
		if h || p {
			if !h {
				host = now[proto+".host"]
			}
			if !p {
				port = now[proto+".port"]
			}
			if err := set(opt, host.Text, port.Text, "off"); err != nil {
				return err
			}
			// Setting an address also enables the proxy.
			if !e {
				enabled = now[proto+".enabled"]
			}
			e = enabled.Text != "on"
		}
		if e {
			if err := set(opt+"state", enabled.Text); err != nil {
				return err
			}
		}
	}
	for _, opt := range []struct{ key, cmd string }{{"pac", "autoproxystate"}, {"discovery", "proxyautodiscovery"}} {
		if v, ok := changes[opt.key]; ok {
			if err := set(opt.cmd, v.Text); err != nil {
				return err
			}
		}
	}
	if v, ok := changes["bypass"]; ok {
		domains := strings.Split(v.Text, "\n")
		if v.Text == "" {
			domains = []string{"Empty"}
		}
		return set("proxybypassdomains", domains...)
	}
	return nil
}
