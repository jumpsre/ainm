package sysproxy

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// dconf read includes site defaults on layered profiles. If both reads
// return the same GVariant, distinguish an explicit copy from inheritance
// by reading just the writable database. All writes use the active profile.
func dconfValue(ctx context.Context, path string) (Value, error) {
	active, err := command(ctx, "dconf", "read", path)
	if err != nil || active == "" {
		return Value{}, err
	}
	inherited, err := command(ctx, "dconf", "read", "-d", path)
	if err != nil {
		return Value{}, err
	}
	if active != inherited {
		return value(active), nil
	}

	source, err := userSource()
	if err != nil {
		return Value{}, err
	}
	user, err := commandWith(ctx, "dconf", func(cmd *exec.Cmd) {
		cmd.Env = append(cmd.Environ(), "DCONF_PROFILE=/dev/stdin")
		cmd.Stdin = strings.NewReader(source + "\n")
	}, "read", path)
	if err != nil {
		return Value{}, err
	}
	if user != "" && user != active {
		return Value{}, errors.New("dconf user value is overridden by policy")
	}
	return Value{Set: user != "", Text: active}, nil
}

// dconf's profile precedence is documented in engine/dconf-engine-profile.c.
// This is only needed when the active profile supplies a site default.
func userSource() (string, error) {
	// A mandatory profile takes precedence even over DCONF_PROFILE, so a
	// second dconf process cannot isolate its writable layer.
	mandatory := filepath.Join("/run/dconf/user", strconv.Itoa(os.Getuid()))
	if _, err := os.Stat(mandatory); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return "", err
		}
		return "", errors.New("cannot distinguish user and mandatory dconf policy values")
	}
	var files []string
	profile, explicit := os.LookupEnv("DCONF_PROFILE")
	if !explicit {
		if runtime := os.Getenv("XDG_RUNTIME_DIR"); runtime != "" {
			files = append(files, filepath.Join(runtime, "dconf/profile"))
		}
		profile = "user"
	}
	if filepath.IsAbs(profile) {
		files = append(files, profile)
	} else {
		dirs := os.Getenv("XDG_DATA_DIRS")
		if dirs == "" {
			dirs = "/usr/local/share:/usr/share"
		}
		for _, dir := range append([]string{"/etc"}, filepath.SplitList(dirs)...) {
			if filepath.IsAbs(dir) {
				files = append(files, filepath.Join(dir, "dconf/profile", profile))
			}
		}
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		for _, line := range strings.Split(string(data), "\n") {
			line, _, _ = strings.Cut(line, "#")
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "user-db:") || strings.HasPrefix(line, "service-db:") {
				return line, nil
			}
			break
		}
		return "", errors.New("dconf profile has no supported writable database")
	}
	return "", errors.New("unable to locate layered dconf profile")
}
