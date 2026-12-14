package artifact

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLocalFileURLPathRoundTripsNativePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "artifact payload.bin")
	rawURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()

	got, err := LocalFileURLPath(rawURL)
	if err != nil {
		t.Fatalf("LocalFileURLPath: %v", err)
	}
	if got != filepath.Clean(path) {
		t.Fatalf("resolved path = %q, want %q", got, filepath.Clean(path))
	}
}

func TestLocalFileURLPathHandlesWindowsDriveForms(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows drive-qualified file URLs are platform-specific")
	}

	want := filepath.FromSlash("C:/neuron/runtime.bin")
	for _, rawURL := range []string{
		"file://C:/neuron/runtime.bin",
		"file:///C:/neuron/runtime.bin",
		"file://localhost/C:/neuron/runtime.bin",
	} {
		got, err := LocalFileURLPath(rawURL)
		if err != nil {
			t.Fatalf("LocalFileURLPath(%q): %v", rawURL, err)
		}
		if got != filepath.Clean(want) {
			t.Fatalf("LocalFileURLPath(%q) = %q, want %q", rawURL, got, filepath.Clean(want))
		}
	}
}

func TestLocalFileURLPathPreservesNetworkAuthority(t *testing.T) {
	rawURL := "file://server/share/runtime.bin"
	got, err := LocalFileURLPath(rawURL)
	if err != nil {
		t.Fatalf("LocalFileURLPath: %v", err)
	}
	want := filepath.Clean(string(os.PathSeparator) + string(os.PathSeparator) + "server" + filepath.FromSlash("/share/runtime.bin"))
	if got != want {
		t.Fatalf("resolved path = %q, want %q", got, want)
	}
}

func TestLocalFileURLPathRejectsNonFileScheme(t *testing.T) {
	if _, err := LocalFileURLPath("https://example.invalid/runtime.bin"); !errors.Is(err, ErrManifestInvalid) {
		t.Fatalf("LocalFileURLPath error = %v, want ErrManifestInvalid", err)
	}
}
