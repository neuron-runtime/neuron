package artifact

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
)

// LocalFileURLPath resolves a file:// URL to a native local path. On Windows,
// drive-qualified URLs may encode the drive as the URL host (file://C:/path)
// or as the first path segment (file:///C:/path); both forms are supported.
// Non-local authorities are preserved as UNC/network paths.
func LocalFileURLPath(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("parse local artifact URL: %w", err)
	}
	if u.Scheme != "file" {
		return "", fmt.Errorf("%w: expected file URL, got %q", ErrManifestInvalid, u.Scheme)
	}

	path := u.Path
	switch {
	case runtime.GOOS == "windows" && len(u.Host) == 2 && u.Host[1] == ':':
		path = filepath.FromSlash(u.Host + u.Path)
	case runtime.GOOS == "windows" && (u.Host == "" || u.Host == "localhost") && len(path) >= 3 && path[0] == '/' && path[2] == ':':
		path = filepath.FromSlash(path[1:])
	case u.Host != "" && u.Host != "localhost":
		path = string(os.PathSeparator) + string(os.PathSeparator) + u.Host + filepath.FromSlash(path)
	default:
		path = filepath.FromSlash(path)
	}
	if path == "" {
		return "", fmt.Errorf("%w: file URL has an empty path", ErrManifestInvalid)
	}
	return filepath.Clean(path), nil
}
