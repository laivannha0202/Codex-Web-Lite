package tunnel

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/pe"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

const (
	windowsAsset      = "tunnel-client-v0.0.22-windows-amd64.zip"
	windowsURL        = ReleasesURL + "/download/v0.0.22/" + windowsAsset
	windowsArchiveSHA = "20dc25781971fdb99e6fe60fcdd154f1f1b49f4159438f5f63bb0e5e685727b1"
	windowsBinarySHA  = "db5a5320d34e958df3622c10f3c5419cc87fdfcef4d902eb242fb2649c14107d"
	archiveLimit      = 40 << 20
)

func ManagedWindowsPath(dir string) string {
	return filepath.Join(dir, "tunnel-client-v0.0.22", "tunnel-client.exe")
}

// WindowsClient prefers an installed client. A Gateway-managed copy is reused
// only if it still matches the digest of the official archive's executable.
func WindowsClient(dir string) (string, error) {
	path := ManagedWindowsPath(dir)
	data, err := readWindowsBinary(path)
	if errors.Is(err, os.ErrNotExist) {
		path, err = Discover("")
		if err != nil {
			return "", err
		}
		data, err = readWindowsBinary(path)
		if err != nil || digest(data) != windowsBinarySHA {
			return "", errors.New("installed tunnel-client is not the verified Windows x64 v0.0.22 build; use the Dashboard download")
		}
		return path, nil
	}
	if err != nil || digest(data) != windowsBinarySHA {
		return "", errors.New("Gateway-managed tunnel-client failed integrity verification")
	}
	return path, nil
}

func InstallWindowsClient(ctx context.Context, dir string) (string, error) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return "", errors.New("managed tunnel-client download requires Windows x64")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, windowsURL, nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || r.URL.Scheme != "https" || (r.URL.Hostname() != "github.com" && r.URL.Hostname() != "release-assets.githubusercontent.com") {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("could not download tunnel-client from GitHub")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub tunnel-client download returned HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, archiveLimit+1))
	if err != nil {
		return "", errors.New("could not read the official tunnel-client release archive")
	}
	binary, err := windowsExecutable(data)
	if err != nil {
		return "", err
	}
	path := ManagedWindowsPath(dir)
	if err := config.EnsurePrivateDir(filepath.Dir(path)); err != nil {
		return "", err
	}
	return path, config.WriteFileAtomic(path, binary)
}

func windowsExecutable(data []byte) ([]byte, error) {
	if len(data) > archiveLimit || digest(data) != windowsArchiveSHA {
		return nil, errors.New("official tunnel-client release SHA-256 mismatch")
	}
	zip, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, entry := range zip.File {
		if entry.Name != "tunnel-client.exe" || !entry.Mode().IsRegular() || entry.UncompressedSize64 > archiveLimit {
			continue
		}
		r, err := entry.Open()
		if err != nil {
			return nil, err
		}
		bin, err := io.ReadAll(io.LimitReader(r, archiveLimit+1))
		_ = r.Close()
		if err != nil || digest(bin) != windowsBinarySHA {
			return nil, errors.New("official tunnel-client executable SHA-256 mismatch")
		}
		return bin, validateWindowsExecutable(bin)
	}
	return nil, errors.New("release archive lacks the Windows tunnel-client executable")
}

func readWindowsBinary(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > archiveLimit {
		return nil, errors.New("tunnel-client is not a bounded regular file")
	}
	return os.ReadFile(path)
}

func validateWindowsExecutable(data []byte) error {
	f, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return errors.New("tunnel-client is not a Windows executable")
	}
	defer f.Close()
	if f.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || f.OptionalHeader == nil {
		return errors.New("tunnel-client is not a Windows x64 executable")
	}
	return nil
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
