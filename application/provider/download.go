package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/neuron-runtime/neuron/application/internal/artifact"
)

// Downloader fetches a package artifact into a local temporary file. It is
// the provider-side equivalent of the capability runtime downloader: sources
// describe where an artifact lives, the installer owns fetching and
// verifying it before anything becomes visible in the store.
type Downloader interface {
	// Download fetches url. When expectSHA256 is non-empty, the downloaded
	// file's digest must match it (artifact.ErrChecksumMismatch otherwise).
	// The returned path is temporary; the caller must remove it.
	Download(ctx context.Context, rawURL, expectSHA256 string) (path string, err error)
}

// HTTPDownloader fetches http(s) and file:// artifact URLs.
type HTTPDownloader struct {
	Client *http.Client
}

// NewHTTPDownloader returns a downloader with a bounded timeout.
func NewHTTPDownloader() *HTTPDownloader {
	return &HTTPDownloader{Client: &http.Client{Timeout: 5 * time.Minute}}
}

// Download streams rawURL into a temporary file inside dir. file:// URLs are
// copied from a checked regular file; http(s) response bodies are streamed
// directly to disk. The SHA-256 digest of the saved bytes is verified when
// expectSHA256 is declared.
func (d *HTTPDownloader) Download(ctx context.Context, rawURL, expectSHA256 string) (string, error) {
	source, err := d.fetch(ctx, rawURL)
	if err != nil {
		return "", err
	}

	dir, err := os.MkdirTemp("", "neuron-provider-*")
	if err != nil {
		_ = source.Close()
		return "", err
	}
	cleanup := func() {
		_ = os.RemoveAll(dir)
	}

	name := downloadName(rawURL)
	if name == "." || name == ".." || filepath.IsAbs(name) || filepath.Base(name) != name || strings.ContainsAny(name, `/\`) {
		_ = source.Close()
		cleanup()
		return "", fmt.Errorf("%w: invalid provider artifact file name %q", artifact.ErrManifestInvalid, name)
	}

	path := filepath.Join(dir, name)
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		_ = source.Close()
		cleanup()
		return "", err
	}

	_, copyErr := io.Copy(out, source)
	sourceCloseErr := source.Close()
	outCloseErr := out.Close()
	if copyErr != nil {
		cleanup()
		return "", copyErr
	}
	if sourceCloseErr != nil {
		cleanup()
		return "", sourceCloseErr
	}
	if outCloseErr != nil {
		cleanup()
		return "", outCloseErr
	}

	if expectSHA256 != "" {
		got, err := artifact.DigestFile(path)
		if err != nil {
			cleanup()
			return "", err
		}
		if got != expectSHA256 {
			cleanup()
			return "", fmt.Errorf("%w: %s digest %s, want %s", artifact.ErrChecksumMismatch, name, got, expectSHA256)
		}
	}

	return path, nil
}

func (d *HTTPDownloader) fetch(ctx context.Context, rawURL string) (io.ReadCloser, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse provider artifact URL: %w", err)
	}
	if u.Scheme == "file" {
		path := u.Path
		switch {
		case runtime.GOOS == "windows" && len(u.Host) == 2 && u.Host[1] == ':':
			// file://C:/path is parsed with the drive letter as URL host.
			path = filepath.FromSlash(u.Host + u.Path)
		case runtime.GOOS == "windows" && u.Host == "" && len(path) >= 3 && path[0] == '/' && path[2] == ':':
			// file:///C:/path is the canonical drive-qualified form.
			path = filepath.FromSlash(path[1:])
		case u.Host != "" && u.Host != "localhost":
			path = string(filepath.Separator) + string(filepath.Separator) + u.Host + filepath.FromSlash(u.Path)
		default:
			path = filepath.FromSlash(path)
		}
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: provider artifact source %q is not a regular file", artifact.ErrManifestInvalid, path)
		}
		source, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		openedInfo, err := source.Stat()
		if err != nil {
			_ = source.Close()
			return nil, err
		}
		if !openedInfo.Mode().IsRegular() || !os.SameFile(info, openedInfo) {
			_ = source.Close()
			return nil, fmt.Errorf("%w: provider artifact source %q changed while opening", artifact.ErrManifestInvalid, path)
		}
		return source, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	client := d.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", scrubProviderURL(rawURL), err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("download %s: %s", scrubProviderURL(rawURL), resp.Status)
	}
	return resp.Body, nil
}

func scrubProviderURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	u.User = nil
	return u.String()
}

// downloadName derives a local file name from the URL path, falling back to
// a stable placeholder so identical URLs map to identical names.
func downloadName(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Path == "" {
		return "artifact"
	}
	base := filepath.Base(u.Path)
	if base == "." || base == "/" || base == "" {
		return "artifact"
	}
	return base
}
