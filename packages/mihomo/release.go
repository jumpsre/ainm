package mihomo

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const Version = "v1.19.34"

var digests = map[string]string{
	"amd64": "223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc",
	"arm64": "daaf78a6240a282cdfd75bcbf98fe321f6bd52765cc29e79f344191198f0b50f",
}

func verify(f *os.File, digest string) error {
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return err
	}
	if got := fmt.Sprintf("%x", hash.Sum(nil)); got != digest {
		return fmt.Errorf("SHA256 mismatch for %s: got %s, want %s", f.Name(), got, digest)
	}
	_, err := f.Seek(0, io.SeekStart)
	return err
}

func download(ctx context.Context, path, digest string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	url := "https://github.com/MetaCubeX/mihomo/releases/download/" + Version + "/" + filepath.Base(path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Timeout: 2 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, res.Status)
	}
	if _, err := io.Copy(f, res.Body); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := verify(f, digest); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// unpack installs the verified release into a new, private per-manager directory.
func unpack(ctx context.Context, cache, dir string) (string, error) {
	digest, ok := digests[runtime.GOARCH]
	if runtime.GOOS != "linux" || !ok {
		return "", fmt.Errorf("unsupported Mihomo release for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	if cache == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		cache = filepath.Join(base, "ainm-test", "mihomo")
	}
	path := filepath.Join(cache, Version, "mihomo-linux-"+runtime.GOARCH+"-"+Version+".gz")
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		if err := download(ctx, path, digest); err != nil {
			return "", err
		}
		f, err = os.Open(path)
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := verify(f, digest); err != nil {
		return "", err
	}
	reader, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer reader.Close()
	bin := filepath.Join(dir, "mihomo")
	out, err := os.OpenFile(bin, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, reader)
	closeErr := out.Close()
	if err != nil {
		return "", err
	}
	return bin, closeErr
}
