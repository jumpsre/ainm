//go:build ainm_kernel

package main

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The packaging step supplies the pinned, uncompressed executable here.
//
//go:embed mihomo
var kernelImage string

func packagedKernel(dir string) (string, string, error) {
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(kernelImage)))
	path := filepath.Join(dir, "kernel-"+sum)
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		if err = atomicFile(path, 0700, strings.NewReader(kernelImage)); err != nil {
			return "", "", err
		}
	} else if err != nil {
		return "", "", err
	}
	// StartBinary verifies the file against the embedded bytes on every launch.
	return path, sum, nil
}
