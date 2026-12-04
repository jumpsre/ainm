package mihomo

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var ErrIntegrity = errors.New("SHA256 mismatch")

const Version = "v1.19.34"

// Published SHA-256 values at github.com/MetaCubeX/mihomo/releases/expanded_assets/v1.19.34.
var digests = map[string]string{
	"linux/amd64":   "223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc",
	"linux/arm64":   "daaf78a6240a282cdfd75bcbf98fe321f6bd52765cc29e79f344191198f0b50f",
	"darwin/amd64":  "089b033be801ff365b6558851115238b443b237433aa0841bc3fa41ad75a3927",
	"darwin/arm64":  "1a7a20eca63fbbaec90137717465bfde488d0db2a3a79b8fadebf9b2545b6e4c",
	"windows/amd64": "f6b855de8722781caea62686f0301f89625fc558d48c1103ffdd98dad7f7f488",
	"windows/arm64": "076cb04a21377675bcf009b8d1dd83006ce2464aa537e37bce1faf6d3504f554",
}

func archiveName() string {
	ext := ".gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	return "mihomo-" + runtime.GOOS + "-" + runtime.GOARCH + "-" + Version + ext
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return fmt.Sprintf("%x", h.Sum(nil)), err
}

func verify(f *os.File, digest string) error {
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return err
	}
	if got := fmt.Sprintf("%x", hash.Sum(nil)); got != digest {
		return fmt.Errorf("%w for %s: got %s, want %s", ErrIntegrity, f.Name(), got, digest)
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

// Unpack installs the verified release into a new, private per-manager directory.
func Unpack(ctx context.Context, cache, dir string) (string, error) {
	digest, ok := digests[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return "", fmt.Errorf("unsupported Mihomo release for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	offline := os.Getenv("AINM_MIHOMO_CACHE") != ""
	if cache == "" {
		cache = os.Getenv("AINM_MIHOMO_CACHE")
	}
	if cache == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		cache = filepath.Join(base, "ainm-test", "mihomo")
	}
	path := filepath.Join(cache, Version, archiveName())
	f, err := os.Open(path)
	if os.IsNotExist(err) && !offline {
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
	reader, err := archiveReader(f)
	if err != nil {
		return "", err
	}
	defer reader.Close()
	bin := filepath.Join(dir, "mihomo")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	out, err := os.OpenFile(bin, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, reader)
	if err = errors.Join(err, out.Close()); err != nil {
		return "", errors.Join(err, os.Remove(bin))
	}
	return bin, nil
}

func archiveReader(f *os.File) (io.ReadCloser, error) {
	if runtime.GOOS != "windows" {
		return gzip.NewReader(f)
	}
	stat, err := f.Stat()
	if err != nil {
		return nil, err
	}
	z, err := zip.NewReader(f, stat.Size())
	if err != nil {
		return nil, err
	}
	var executable *zip.File
	for _, entry := range z.File {
		if !strings.HasSuffix(entry.Name, ".exe") {
			continue
		}
		if executable != nil {
			return nil, errors.New("ambiguous Windows release contents")
		}
		executable = entry
	}
	if executable == nil {
		return nil, errors.New("unexpected Windows release contents")
	}
	return executable.Open()
}
