// Package shell assembles the desktop client (docs/plan/M3d-plan.md section
// 2.1): the real core (packages/clientcore) with its data directory, the
// system credential store, the pinned kernel and the device's description;
// the main window showing internal/ui; the tray; the startup self-check.
package shell

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/mihomo"
)

// Version is the client's version; mygo.json carries the same (tested).
const Version = "0.1.1"

// AppName and Identifier are the program's name and identifier
// (mygo.json). Identifier is also the credential store's service.
const (
	AppName    = "AI Network Manager"
	Identifier = "com.ainm.desktop"
)

// KernelVersion is the pinned Mihomo version.
const KernelVersion = mihomo.Version

// kernelHashes are the SHA-256 of the pinned Mihomo executables, by target
// (docs/plan/M3d-plan.md section 4.1: computed from the official archives,
// whose own hashes packages/mihomo pins).
var kernelHashes = map[string]string{
	"linux/amd64":   "0a68807c7c93963bb66d07717fe0f3ac3945b422b525f8a1e19438d278d7ae11",
	"linux/arm64":   "022da41e03ce70641a2f50c485b4f69ade8f1c7aeeece2cf1ec45c614a029441",
	"darwin/amd64":  "47e7907accf265c611d7a16ff1e922b25c080bb18f42de7d51f6714ac52065f9",
	"darwin/arm64":  "a55a9073f9b7b1fa596a82c034d2dae3407ec34732102b6e42c5513ce3033f34",
	"windows/amd64": "3252ed9449c0e904fd07452b18366b90da77e14a5696e567de11d7839d6cf4b6",
	"windows/arm64": "aaec9e412c6dc5103bec026c697c9447e6001a55e0151e2cce0419837d357ce5",
}

// signedKernelHash is the SHA-256 of the kernel as a macOS package ships
// it. Signing an executable rewrites it, so on macOS CI signs the official
// kernel itself before the build (after checking it against kernelHashes)
// and writes the signed file's hash here with
// -ldflags -X github.com/jumpsre/ainm/apps/desktop/internal/shell.signedKernelHash=<hex>
// (docs/plan/M3d1-plan.md section 2.1). Empty in builds that do not set it.
var signedKernelHash string

// KernelHash is the pinned hash of this target's kernel.
func KernelHash() string { return kernelHashFor(runtime.GOOS, runtime.GOARCH, signedKernelHash) }

// kernelHashFor is the hash the program checks its kernel against: on macOS
// the signed kernel's hash written at build time, or the official one when
// none was written (development and test builds run the unsigned official
// kernel); a written value that is not a SHA-256 is refused (empty, so the
// kernel does not start). Elsewhere always the official hash.
func kernelHashFor(goos, goarch, signed string) string {
	if goos == "darwin" && signed != "" {
		if !isSHA256(signed) {
			return ""
		}
		return signed
	}
	return kernelHashes[goos+"/"+goarch]
}

func isSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// KernelHashes are the pinned hashes of every target, for the packaging checks.
func KernelHashes() map[string]string {
	out := make(map[string]string, len(kernelHashes))
	for k, v := range kernelHashes {
		out[k] = v
	}
	return out
}

// kernelName is the kernel's file name on this platform.
func kernelName() string {
	if runtime.GOOS == "windows" {
		return "mihomo.exe"
	}
	return "mihomo"
}

// kernelPath is where the installed kernel is: bin/ of the resources, into
// which packaging merges resources/<goos>-<goarch>/ (4.1). Test builds may
// override it (overrides).
func kernelPath(resources string) string {
	if p := overrides.kernel(); p != "" {
		return p
	}
	return filepath.Join(resources, "bin", kernelName())
}

// BuiltinServer is the built-in server: the real one in release builds,
// a placeholder in test builds (overrides, M3 decision 12), so that no test
// program can reach the real server.
var BuiltinServer = overrides.server(releaseServer)

// releaseServer is the real server and its signing key, as the product
// manager confirmed them (docs/plan/M3e-plan.md section 2.1).
var releaseServer = port.ServerDefaults{
	BaseURL: "https://ainm-client-api.aihubfun.com",
	Keys: []port.ServerKey{{
		KID:         "54446a2a-621b-4848-ae57-10d8e30f5984",
		PublicKey:   "GrIKeixmgEjiEQIX-fLS2kigtsahXchSHwt8j7wTq0s",
		Fingerprint: "3dbb247532a5c361e580f502ddab6be1006a1aaea5a0fb2953d98ec5f130e97b",
	}},
}

// device describes this installation to the server.
func device() port.Device {
	name, err := os.Hostname()
	if err != nil || name == "" {
		name = runtime.GOOS + " device"
	}
	if r := []rune(name); len(r) > 100 {
		name = string(r[:100])
	}
	return port.Device{Name: name, OS: runtime.GOOS, Arch: runtime.GOARCH, ClientVersion: Version}
}
