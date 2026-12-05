package sysproxy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type kde struct{}

func (kde) targets(context.Context) ([]string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	return []string{filepath.Join(dir, "kioslaverc")}, nil
}

var kdeKeys = []string{"ProxyType", "httpProxy", "httpsProxy", "socksProxy", "NoProxyFor", "ReversedException"}
var errLocked = errors.New("kioslaverc proxy settings are locked")

// KConfig uses backslash escapes in group names, keys and values.
func kunescape(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i == len(s) {
			return "", errors.New("incomplete KConfig escape")
		}
		switch s[i] {
		case 's':
			b.WriteByte(' ')
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case '\\':
			b.WriteByte('\\')
		case 'x':
			if i+2 >= len(s) {
				return "", errors.New("incomplete KConfig hex escape")
			}
			n, e := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if e != nil {
				return "", errors.New("invalid KConfig hex escape")
			}
			b.WriteByte(byte(n))
			i += 2
		default:
			return "", errors.New("unsupported KConfig escape")
		}
	}
	return b.String(), nil
}
func kescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case ' ':
			if i == 0 || i == len(s)-1 {
				b.WriteString(`\s`)
			} else {
				b.WriteByte(c)
			}
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 32 {
				fmt.Fprintf(&b, `\x%02x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}

type ini struct {
	lines  []string
	index  map[string]int
	values Settings
	insert int
	locked bool
}

func parseINI(data string) (*ini, error) {
	f := &ini{lines: strings.SplitAfter(data, "\n"), index: map[string]int{}, values: Settings{}, insert: -1}
	for _, key := range kdeKeys {
		f.values[key] = Value{}
	}
	inProxy := false
	for i, line := range f.lines {
		s := strings.TrimSpace(line)
		if s == "[$i]" {
			f.locked = true
		}
		if strings.HasPrefix(s, "[") {
			group := strings.TrimSuffix(s, "[$i]")
			name, _ := kunescape(group)
			inProxy = name == "[Proxy Settings]"
			if inProxy {
				f.insert = i + 1
				if group != s {
					f.locked = true
				}
			}
			continue
		}
		if !inProxy {
			continue
		}
		f.insert = i + 1
		raw, v, assigned := strings.Cut(s, "=")
		raw = strings.TrimSpace(raw)
		key, flags, _ := strings.Cut(raw, "[")
		key, err := kunescape(key)
		if err != nil || !slices.Contains(kdeKeys, key) {
			continue
		}
		if flags != "" {
			if strings.Contains(flags, "$i") {
				f.locked = true
			} else {
				return nil, errors.New("unsupported modifier on kioslaverc proxy key")
			}
		}
		if !assigned {
			continue
		}
		if _, dup := f.index[key]; dup {
			return nil, errors.New("duplicate kioslaverc proxy key")
		}
		decoded, err := kunescape(strings.TrimSpace(v))
		if err != nil {
			return nil, err
		}
		f.index[key] = i
		f.values[key] = value(decoded)
	}
	return f, nil
}

func loadINI(path string) (*ini, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return parseINI(string(data))
}
func kdeConfig(target string) (*ini, error) {
	if !filepath.IsAbs(target) || filepath.Base(target) != "kioslaverc" {
		return nil, errors.New("invalid kioslaverc path")
	}
	dirs := os.Getenv("XDG_CONFIG_DIRS")
	if dirs == "" {
		dirs = "/etc/xdg"
	}
	for _, dir := range filepath.SplitList(dirs) {
		if !filepath.IsAbs(dir) {
			continue
		}
		policy, err := loadINI(filepath.Join(dir, "kioslaverc"))
		if err != nil {
			return nil, err
		}
		if policy.locked {
			return nil, errLocked
		}
	}
	f, err := loadINI(target)
	if err == nil && f.locked {
		return nil, errLocked
	}
	return f, err
}
func (kde) read(_ context.Context, target string) (Settings, error) {
	f, err := kdeConfig(target)
	if err != nil {
		return nil, err
	}
	return f.values, nil
}
func (f *ini) edit(changes Settings) string {
	var add strings.Builder
	for _, key := range kdeKeys {
		v, ok := changes[key]
		if !ok {
			continue
		}
		if i, exists := f.index[key]; exists {
			if !v.Set {
				f.lines[i] = ""
			} else {
				prefix, _, _ := strings.Cut(f.lines[i], "=")
				end := ""
				if strings.HasSuffix(f.lines[i], "\r\n") {
					end = "\r\n"
				} else if strings.HasSuffix(f.lines[i], "\n") {
					end = "\n"
				}
				f.lines[i] = prefix + "=" + kescape(v.Text) + end
			}
			continue
		}
		if v.Set {
			add.WriteString(key + "=" + kescape(v.Text) + "\n")
		}
	}
	if add.Len() == 0 {
		return strings.Join(f.lines, "")
	}
	pos := f.insert
	group := ""
	if pos < 0 {
		pos = len(f.lines)
		group = "[Proxy Settings]\n"
	}
	before := strings.Join(f.lines[:pos], "")
	if before != "" && !strings.HasSuffix(before, "\n") {
		before += "\n"
	}
	return before + group + add.String() + strings.Join(f.lines[pos:], "")
}
func (kde) write(ctx context.Context, target string, now, changes Settings) error {
	f, err := kdeConfig(target)
	if err != nil {
		return err
	}
	for k, v := range now {
		if f.values[k] != v {
			return ErrChanged
		}
	}
	originalFile := strings.Join(f.lines, "")
	data := f.edit(changes)
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".kioslaverc-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if info, err := os.Lstat(target); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("kioslaverc is not a regular file")
		}
		if err := tmp.Chmod(info.Mode().Perm()); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err = tmp.WriteString(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// An editor may have saved unrelated keys while the temp file was being
	// written. Leave its new version intact and let the caller retry.
	latest, err := kdeConfig(target)
	if err != nil {
		return err
	}
	if strings.Join(latest.lines, "") != originalFile {
		return errors.New("kioslaverc changed during write")
	}
	if err = os.Rename(tmp.Name(), target); err != nil {
		return err
	}
	// Both KF5 and KF6 subscribe to this same session-bus signal. A
	// broadcast (no destination) reaches running applications of both.
	// See Scheduler::Scheduler() in the two KIO source trees:
	// https://github.com/KDE/kio/blob/v5.116.0/src/core/scheduler.cpp#L689-L705
	// https://github.com/KDE/kio/blob/master/src/core/scheduler.cpp#L526-L542
	if _, err := command(ctx, "dbus-send", "--session", "--type=signal", "/KIO/Scheduler", "org.kde.KIO.Scheduler.reparseSlaveConfiguration", "string:"); err != nil {
		log.Print("sysproxy: KDE reload notification failed")
	}
	return nil
}
