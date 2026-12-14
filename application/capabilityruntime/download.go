package capabilityruntime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/neuron-runtime/neuron/application/internal/artifact"
)

// Downloader fetches package artifacts. Implementations must be safe for
// concurrent use.
type Downloader interface {
	// Download retrieves the resource at url into dst. When url addresses a
	// directory, dst is created as a directory and populated recursively.
	Download(ctx context.Context, url, dst string) error
}

// HTTPDownloader fetches artifacts over http(s):// and file:// URLs. It is the
// default downloader used by the Installer.
type HTTPDownloader struct {
	Client *http.Client
}

// NewHTTPDownloader returns a downloader with sane timeouts.
func NewHTTPDownloader() *HTTPDownloader {
	return &HTTPDownloader{
		Client: &http.Client{Timeout: 5 * time.Minute},
	}
}

func (d *HTTPDownloader) Download(ctx context.Context, rawURL, dst string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("parse artifact url: %w", err)
	}

	switch u.Scheme {
	case "":
		return copyLocal(u.Path, dst)
	case "file":
		path, err := artifact.LocalFileURLPath(rawURL)
		if err != nil {
			return err
		}
		return copyLocal(path, dst)
	case "http", "https":
		return d.downloadRemote(ctx, rawURL, dst)
	default:
		return fmt.Errorf("unsupported artifact url scheme %q", u.Scheme)
	}
}

func (d *HTTPDownloader) downloadRemote(ctx context.Context, rawURL, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}

	resp, err := d.Client.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", scrubURL(rawURL), err)
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: unexpected status %d", scrubURL(rawURL), resp.StatusCode)
	}

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, resp.Body); err != nil {
		return fmt.Errorf("download %s: %w", scrubURL(rawURL), err)
	}
	return nil
}

// scrubURL returns url with credentials masked for safe logging/diagnostics.
func scrubURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	if u.User != nil {
		u.User = nil
	}
	return u.String()
}

func copyLocal(source, dst string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return fmt.Errorf("artifact %s: %w", source, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: local artifact %q is a symbolic link", artifact.ErrManifestInvalid, source)
	}

	if info.IsDir() {
		return copyDir(source, dst)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: local artifact %q is not a regular file or directory", artifact.ErrManifestInvalid, source)
	}

	mode := os.FileMode(0o644)
	if info.Mode().Perm()&0o111 != 0 {
		mode = 0o755
	}
	return copyRegularFile(source, dst, mode)
}

func copyDir(source, dst string) error {
	info, err := os.Lstat(dst)
	created := false
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(dst, 0o755); err != nil {
			return err
		}
		created = true
	} else if err != nil {
		return err
	} else if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%w: local artifact destination %q is not a real directory", artifact.ErrManifestInvalid, dst)
	}

	if err := artifact.CopyDir(source, dst); err != nil {
		if created {
			if cleanupErr := os.RemoveAll(dst); cleanupErr != nil {
				return fmt.Errorf("%w (clean partial local copy: %v)", err, cleanupErr)
			}
		}
		return err
	}
	return nil
}

// copyRegularFile copies a checked regular file to a new destination without
// buffering the complete payload. Existing destination files are replaced
// only after rejecting links and non-regular entries; creation is exclusive
// after removal so a raced-in symlink cannot be followed.
func copyRegularFile(source, dst string, mode os.FileMode) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("%w: artifact source %q is not a regular file", artifact.ErrManifestInvalid, source)
	}

	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	openedInfo, err := in.Stat()
	if err != nil {
		return err
	}
	if !openedInfo.Mode().IsRegular() || !os.SameFile(info, openedInfo) {
		return fmt.Errorf("%w: artifact source %q changed while opening", artifact.ErrManifestInvalid, source)
	}

	if existing, err := os.Lstat(dst); err == nil {
		if existing.Mode()&os.ModeSymlink != 0 || !existing.Mode().IsRegular() {
			return fmt.Errorf("%w: artifact destination %q is not a regular file", artifact.ErrManifestInvalid, dst)
		}
		if err := os.Remove(dst); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.Remove(dst)
		}
	}()

	_, copyErr := io.Copy(out, in)
	inputCloseErr := in.Close()
	if copyErr != nil {
		_ = out.Close()
		return copyErr
	}
	if inputCloseErr != nil {
		_ = out.Close()
		return inputCloseErr
	}
	if err := out.Chmod(mode); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	complete = true
	return nil
}

// FileName returns the base file name of a URL path.
func FileName(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	base := filepath.Base(u.Path)
	if base == "" || base == "." || strings.HasSuffix(base, "/") {
		return ""
	}
	return base
}
