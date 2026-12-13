package provider_test

import (
	"archive/tar"
	"compress/gzip"
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/neuron-runtime/neuron/application/internal/artifact"
	"github.com/neuron-runtime/neuron/application/provider"
)

// writeTarGz packs dir's files (paths relative to dir) into a .tar.gz.
func writeTarGz(t *testing.T, dir, archive string) {
	t.Helper()
	f, err := os.Create(archive)
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()

	err = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		hdr := &tar.Header{
			Name: filepath.ToSlash(rel),
			Mode: 0o644,
			Size: int64(len(data)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err = tw.Write(data)
		return err
	})
	if err != nil {
		t.Fatalf("walk source dir: %v", err)
	}
}

func TestHTTPDownloaderFileURL(t *testing.T) {
	dir := t.TempDir()
	payload := filepath.Join(dir, "pkg.tar.gz")
	if err := os.WriteFile(payload, []byte("payload-bytes"), 0o644); err != nil {
		t.Fatalf("write payload: %v", err)
	}

	d := provider.NewHTTPDownloader()
	got, err := d.Download(context.Background(), "file://"+payload, "")
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	defer os.RemoveAll(filepath.Dir(got))
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("read downloaded: %v", err)
	}
	if string(data) != "payload-bytes" {
		t.Fatalf("downloaded = %q", data)
	}
}

func TestHTTPDownloaderVerifiesSHA256(t *testing.T) {
	dir := t.TempDir()
	payload := filepath.Join(dir, "pkg.bin")
	if err := os.WriteFile(payload, []byte("payload-bytes"), 0o644); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	sum, err := artifact.DigestFile(payload)
	if err != nil {
		t.Fatalf("digest payload: %v", err)
	}

	d := provider.NewHTTPDownloader()
	if _, err := d.Download(context.Background(), "file://"+payload, sum); err != nil {
		t.Fatalf("Download with correct digest: %v", err)
	}
	_, err = d.Download(context.Background(), "file://"+payload, "sha256:0000000000000000000000000000000000000000000000000000000000000000")
	if !errors.Is(err, artifact.ErrChecksumMismatch) {
		t.Fatalf("Download with wrong digest = %v, want ErrChecksumMismatch", err)
	}
}

func TestInstallFromArtifactFileURL(t *testing.T) {
	// Build a real archive the installer can extract.
	srcDir := writeSource(t, "process", "1.0.0", map[string]string{"payload.bin": "hello"})
	archive := filepath.Join(t.TempDir(), "process-1.0.0-provider.neuron.tar.gz")
	writeTarGz(t, srcDir, archive)

	installer, _ := newInstaller(t)
	res, err := installer.Install(context.Background(), &provider.Package{
		Name:     "process",
		Version:  "1.0.0",
		Registry: "local",
		Artifact: provider.Artifact{URL: "file://" + archive},
	})
	if err != nil {
		t.Fatalf("Install from artifact URL: %v", err)
	}
	if res.Installed.Version != "1.0.0" {
		t.Fatalf("installed = %+v", res.Installed)
	}
}


func TestHTTPDownloaderStreamsUnknownLengthResponse(t *testing.T) {
	payload := bytes.Repeat([]byte("provider-artifact-v1"), 1<<15)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		flusher.Flush()
		const chunkSize = 4096
		for offset := 0; offset < len(payload); offset += chunkSize {
			end := offset + chunkSize
			if end > len(payload) {
				end = len(payload)
			}
			if _, err := w.Write(payload[offset:end]); err != nil {
				return
			}
			flusher.Flush()
		}
	}))
	defer server.Close()

	downloaded, err := provider.NewHTTPDownloader().Download(context.Background(), server.URL+"/provider.bin", "")
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	defer os.RemoveAll(filepath.Dir(downloaded))
	got, err := os.ReadFile(downloaded)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded %d bytes, want %d", len(got), len(payload))
	}
}

func TestHTTPDownloaderRejectsSymlinkedFileURL(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source.bin")
	if err := os.WriteFile(source, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "source-link")
	if err := os.Symlink(source, link); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}

	if _, err := provider.NewHTTPDownloader().Download(context.Background(), "file://"+link, ""); !errors.Is(err, artifact.ErrManifestInvalid) {
		t.Fatalf("Download error = %v, want artifact.ErrManifestInvalid", err)
	}
}
