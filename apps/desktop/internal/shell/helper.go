package shell

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// helperFile, helperHash and helperVersion describe the helper a Linux
// package ships next to the program (docs/plan/M4b-plan.md sections 4.2 and
// 4.7): its file name, the SHA-256 of that file and its version. Packaging
// writes all three with
// -ldflags -X github.com/jumpsre/ainm/apps/desktop/internal/shell.helperFile=<name>
// (and .helperHash=<hex>, .helperVersion=<version>). Empty in builds that
// ship no helper: development builds and the other platforms' packages.
var helperFile, helperHash, helperVersion string

// helperOptions is the packaged helper as the core takes it
// (port.Options.Helper): the zero value in a build without one.
func helperOptions() port.Helper {
	exe, err := os.Executable()
	if err != nil {
		return port.Helper{}
	}
	return helperFor(helperFile, helperHash, helperVersion, exe)
}

// helperFor locates the helper named file in the directory of the program
// exe: only a file name is written at build time, so the same program finds
// its helper in a Debian package (/opt/<slug>/) and in an unpacked archive
// (the user's directory). Without all three values, or with a file that is
// not a plain name or a hash that is not a SHA-256, there is no helper (the
// zero value, so the core reports HelperUnsupported).
func helperFor(file, hash, version, exe string) port.Helper {
	if !isFileName(file) || !isSHA256(hash) || version == "" || exe == "" {
		return port.Helper{}
	}
	return port.Helper{Path: filepath.Join(filepath.Dir(exe), file), SHA256: hash, Version: version}
}

// isFileName reports whether s names a file in a directory, not a path.
func isFileName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\`)
}
