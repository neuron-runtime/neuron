package artifact

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var (
	// ErrManifestInvalid is returned when an artifact manifest is invalid.
	ErrManifestInvalid = errors.New("invalid artifact manifest")
)

// IsArchive reports whether path is a gzip-compressed tarball.
func IsArchive(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	// gzip magic: 1f 8b
	head := make([]byte, 2)
	if _, err := io.ReadFull(f, head); err != nil {
		return false
	}
	return head[0] == 0x1f && head[1] == 0x8b
}

// ExtractTarGz extracts a .tar.gz archive into dst. When every entry shares a
// single top-level directory (the common release layout: <name>-v1.2.0/...)
// that directory is stripped so the payload lands directly in dst.
//
// Only regular files and directories are accepted. Symlinks, hardlinks, device
// entries, names that are not strictly relative and contained in dst, and
// writes through pre-existing symlinks are rejected with an error wrapping
// ErrManifestInvalid. Operations on entry paths are confined to dst by os.Root,
// so a hostile name cannot escape even if the destination tree changes during
// extraction.
func ExtractTarGz(archivePath, dst string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
	}
	info, err := os.Lstat(dst)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: destination %q is a symbolic link", ErrManifestInvalid, dst)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: destination %q is not a directory", ErrManifestInvalid, dst)
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer root.Close()

	tr := tar.NewReader(gz)

	var prefix string

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		if hdr.Typeflag != tar.TypeDir && hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return fmt.Errorf("%w: archive entry %q has unsupported type %d", ErrManifestInvalid, hdr.Name, hdr.Typeflag)
		}

		clean := filepath.ToSlash(hdr.Name)
		if err := checkArchiveName(clean); err != nil {
			return err
		}
		top := topLevel(clean)

		if prefix == "" && top != "" {
			prefix = top + "/"
		}

		rel := clean
		if after, ok := strings.CutPrefix(rel, prefix); ok {
			rel = after
		}
		rel = strings.TrimSuffix(rel, "/")
		if rel == "" {
			continue
		}
		if err := checkArchiveName(rel); err != nil {
			return err
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := ensureArchiveDir(root, rel); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := ensureArchiveDir(root, path.Dir(rel)); err != nil {
				return err
			}
			if _, err := root.Lstat(rel); err == nil {
				return fmt.Errorf("%w: archive entry %q already exists in destination", ErrManifestInvalid, rel)
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			out, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, os.FileMode(hdr.Mode)&0o777)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, tr)
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		}
	}
	return nil
}

func topLevel(name string) string {
	name = filepath.ToSlash(name)
	trimmed := strings.Trim(name, "/")
	if trimmed == "" {
		return ""
	}
	if idx := strings.Index(trimmed, "/"); idx >= 0 {
		return trimmed[:idx]
	}
	return trimmed
}

// checkArchiveName rejects names that could resolve outside the extraction
// root on any supported platform. Tar names use forward slashes; backslashes
// are rejected so a name cannot become a parent separator on Windows.
func checkArchiveName(name string) error {
	trimmed := strings.TrimSuffix(filepath.ToSlash(name), "/")
	if trimmed == "" || strings.HasPrefix(trimmed, "/") || filepath.IsAbs(trimmed) || filepath.VolumeName(trimmed) != "" {
		return fmt.Errorf("%w: unsafe archive path %q", ErrManifestInvalid, name)
	}
	for _, part := range strings.Split(trimmed, "/") {
		if part == "" || part == "." || part == ".." || strings.ContainsRune(part, '\\') {
			return fmt.Errorf("%w: unsafe archive path %q", ErrManifestInvalid, name)
		}
	}
	return nil
}

// ensureArchiveDir creates each parent directory in turn, refusing to traverse
// an existing symlink or a non-directory component.
func ensureArchiveDir(root *os.Root, rel string) error {
	if rel == "" || rel == "." {
		return nil
	}
	current := ""
	for _, part := range strings.Split(rel, "/") {
		if current == "" {
			current = part
		} else {
			current += "/" + part
		}
		info, err := root.Lstat(current)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: symlink in archive path %q", ErrManifestInvalid, current)
			}
			if !info.IsDir() {
				return fmt.Errorf("%w: non-directory in archive path %q", ErrManifestInvalid, current)
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := root.Mkdir(current, 0o755); err != nil {
			return err
		}
	}
	return nil
}
