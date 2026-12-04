//go:build darwin || linux

package clientcore

import "os"

func protectDirectory(path string) error { return os.Chmod(path, 0700) }
