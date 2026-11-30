package artifact

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// ArchiveFile describes one regular file to include in a tar.gz archive. Name
// is a slash-separated path relative to the archive root; Path is the file on
// disk whose bytes are written.
type ArchiveFile struct {
	Name string
	Path string
}

// WriteTarGz writes a deterministic gzip-compressed tar archive at dst from
// files. It shares the extraction-side name rule (checkArchiveName), so every
// archive it produces can be read by ExtractTarGz without ambiguity.
//
// Entries are sorted by name, contain only regular files, carry permission
// bits derived solely from the source executable bit, and use a fixed
// modification time. Equal inputs therefore produce equal archive bytes,
// which makes the archive digest a stable package identity. The archive is
// written to a temporary file in dst's directory and renamed into place, so a
// failure never leaves a partial archive at dst.
func WriteTarGz(dst string, files []ArchiveFile) error {
	if dst == "" {
		return fmt.Errorf("archive destination is empty")
	}
	if len(files) == 0 {
		return fmt.Errorf("archive has no files")
	}

	entries := append([]ArchiveFile(nil), files...)
	seen := make(map[string]struct{}, len(entries))
	for _, file := range entries {
		if err := checkArchiveName(file.Name); err != nil {
			return err
		}
		if file.Path == "" {
			return fmt.Errorf("archive entry %q has no source path", file.Name)
		}
		if _, duplicate := seen[file.Name]; duplicate {
			return fmt.Errorf("%w: duplicate archive entry %q", ErrManifestInvalid, file.Name)
		}
		seen[file.Name] = struct{}{}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })

	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".neuron-archive-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := writeArchive(tmp, entries); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, dst)
}

// writeArchive streams entries into tmp. Keeping it separate lets WriteTarGz
// own temporary-file cleanup while this function owns writer lifecycle.
func writeArchive(tmp *os.File, entries []ArchiveFile) error {
	gz := gzip.NewWriter(tmp)
	tw := tar.NewWriter(gz)

	for _, file := range entries {
		if err := writeArchiveFile(tw, file); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// writeArchiveFile rejects non-regular sources and preserves only the
// executable bit. The size and mode are taken from the opened file so the tar
// header describes exactly the bytes that follow.
func writeArchiveFile(tw *tar.Writer, file ArchiveFile) error {
	if info, err := os.Lstat(file.Path); err != nil {
		return fmt.Errorf("archive entry %q source %q: %w", file.Name, file.Path, err)
	} else if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: archive entry %q source %q is not a regular file", ErrManifestInvalid, file.Name, file.Path)
	}

	src, err := os.Open(file.Path)
	if err != nil {
		return fmt.Errorf("archive entry %q source %q: %w", file.Name, file.Path, err)
	}
	defer src.Close()

	info, err := src.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: archive entry %q source %q is not a regular file", ErrManifestInvalid, file.Name, file.Path)
	}

	mode := int64(0o644)
	if info.Mode()&0o111 != 0 {
		mode = 0o755
	}
	hdr := &tar.Header{
		Name:     file.Name,
		Mode:     mode,
		Size:     info.Size(),
		ModTime:  time.Unix(0, 0).UTC(),
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if _, err := io.Copy(tw, src); err != nil {
		return err
	}
	return nil
}
