package sysproxy

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
)

func detectBackend() string {
	desktops := strings.Split(strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP")), ":")
	for _, backend := range []string{"gnome", "kde"} {
		if slices.Contains(desktops, backend) {
			return backend
		}
	}
	return ""
}
func backendFor(name string) (driver, error) {
	switch name {
	case "gnome":
		return gnome{}, nil
	case "kde":
		return kde{}, nil
	}
	return nil, ErrUnsupported
}

type gnome struct{ singleTarget }

func (g gnome) targets(ctx context.Context) ([]string, error) {
	if _, err := exec.LookPath("gsettings"); err != nil {
		return nil, err
	}
	return g.singleTarget.targets(ctx)
}

func gnomeKey(key string) (schema, name, path string) {
	schema = "org.gnome.system.proxy"
	name = key
	if protocol, field, ok := strings.Cut(key, "."); ok {
		schema += "." + protocol
		name = field
	}
	return schema, name, "/system/proxy/" + strings.ReplaceAll(key, ".", "/")
}

func (gnome) read(ctx context.Context, _ string) (Settings, error) {
	return readGNOME(ctx, nil)
}

// Read the persisted user value as well as the effective value observed by
// applications. Empty dconf output denotes absence; a stored empty string is quoted.
func readGNOME(ctx context.Context, rollbackOriginal Settings) (Settings, error) {
	s := Settings{}
	for _, key := range gnomeKeys() {
		schema, name, path := gnomeKey(key)
		stored, err := dconfValue(ctx, path)
		if err != nil {
			return nil, fmt.Errorf("read stored %s: %w", key, err)
		}
		effective, err := command(ctx, "gsettings", "get", schema, name)
		if err != nil {
			if rollbackOriginal == nil || ctx.Err() != nil {
				return nil, fmt.Errorf("read effective %s: %w", key, err)
			}
			// The writer may have disappeared. For rollback ownership, an
			// absent key can only match an absent original (all targets are
			// explicit). Changes to inherited values require no write.
			effective = stored.Text
			if stored.Text == "" {
				effective = rollbackOriginal[key].Text
			}
		}
		if stored.Text != "" && stored.Text != effective {
			return nil, fmt.Errorf("persisted and effective %s differ", key)
		}
		s[key] = Value{Set: stored.Set, Text: effective}
	}
	return s, nil
}

func gnomeKeys() []string {
	keys := []string{"use-same-proxy", "ignore-hosts"}
	for _, proto := range protocols {
		keys = append(keys, proto+".host", proto+".port")
	}
	return append(keys, "mode")
}
func (gnome) write(ctx context.Context, _ string, _ Settings, changes Settings) error {
	for _, key := range gnomeKeys() {
		v, ok := changes[key]
		if !ok {
			continue
		}
		schema, name, _ := gnomeKey(key)
		args := []string{"reset", schema, name}
		if v.Set {
			args = []string{"set", schema, name, v.Text}
		}
		if _, err := command(ctx, "gsettings", args...); err != nil {
			return fmt.Errorf("write %s: %w", key, err)
		}
	}
	return nil
}

// Rollback writes through dconf when gsettings fails after a partial write.
type gnomeRollback struct{ gnome }

func (gnome) rollbackSnapshot(ctx context.Context, r Record) (driver, Settings, error) {
	now, err := readGNOME(ctx, r.Original)
	return gnomeRollback{}, now, err
}
func (gnomeRollback) write(ctx context.Context, _ string, _ Settings, changes Settings) error {
	for _, key := range gnomeKeys() {
		v, ok := changes[key]
		if !ok {
			continue
		}
		_, _, path := gnomeKey(key)
		args := []string{"reset", path}
		if v.Set {
			args = []string{"write", path, v.Text}
		}
		if _, err := command(ctx, "dconf", args...); err != nil {
			return fmt.Errorf("roll back %s: %w", key, err)
		}
	}
	return nil
}
