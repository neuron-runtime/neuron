package runtimepin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSharedPinsCoexistAndExcludeCollector(t *testing.T) {
	path := filepath.Join(t.TempDir(), "generation.lock")
	first, err := Acquire(context.Background(), path, Shared)
	if err != nil {
		t.Fatalf("acquire first shared pin: %v", err)
	}
	second, err := Acquire(context.Background(), path, Shared)
	if err != nil {
		t.Fatalf("acquire second shared pin: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	if _, err := Acquire(ctx, path, Exclusive); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("exclusive collector error = %v, want context deadline exceeded", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close first pin: %v", err)
	}

	ctx, cancel = context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	if _, err := Acquire(ctx, path, Exclusive); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("collector acquired while second pin remained: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("close second pin: %v", err)
	}

	collector, err := Acquire(context.Background(), path, Exclusive)
	if err != nil {
		t.Fatalf("acquire exclusive collector after pins closed: %v", err)
	}
	if collector.Mode() != Exclusive {
		t.Fatalf("collector mode = %v, want exclusive", collector.Mode())
	}
	if err := collector.Close(); err != nil {
		t.Fatalf("close collector: %v", err)
	}
}

func TestExclusivePinExcludesSharedAndExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "generation.lock")
	held, err := Acquire(context.Background(), path, Exclusive)
	if err != nil {
		t.Fatalf("acquire exclusive pin: %v", err)
	}
	defer held.Close()

	for _, mode := range []Mode{Shared, Exclusive} {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
		_, err := Acquire(ctx, path, mode)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Acquire(%s) error = %v, want deadline exceeded", mode, err)
		}
	}
}

func TestAcquireRejectsInvalidInputs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "generation.lock")
	if _, err := Acquire(context.Background(), path, 0); !errors.Is(err, ErrInvalidMode) {
		t.Fatalf("invalid mode error = %v, want ErrInvalidMode", err)
	}
	if _, err := Acquire(context.Background(), "relative.lock", Shared); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("relative path error = %v, want ErrInvalidPath", err)
	}
	if _, err := Acquire(context.Background(), path, Mode(99)); !errors.Is(err, ErrInvalidMode) {
		t.Fatalf("unknown mode error = %v, want ErrInvalidMode", err)
	}
	if _, err := Acquire(nil, path, Shared); err == nil {
		t.Fatal("Acquire with nil context unexpectedly succeeded")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Acquire(cancelled, path, Shared); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context error = %v, want context.Canceled", err)
	}
}

func TestCloseIsIdempotentAndLockFilePersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "generation.lock")
	lock, err := Acquire(context.Background(), path, Shared)
	if err != nil {
		t.Fatalf("acquire pin: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("persistent lock file missing after Close: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("persistent lock file mode = %v, want regular file", info.Mode())
	}
}

func TestAcquireRejectsDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "not-a-lock-file")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(context.Background(), dir, Shared); err == nil {
		t.Fatal("Acquire on directory unexpectedly succeeded")
	}
}

func TestLockPathIsStableAndGenerationScoped(t *testing.T) {
	root := t.TempDir()
	first, err := LockPath(root, "example:echo", "1.0.0", "sha256:aaaa")
	if err != nil {
		t.Fatalf("LockPath: %v", err)
	}
	repeated, err := LockPath(root, " example:echo ", "1.0.0 ", " sha256:aaaa ")
	if err != nil {
		t.Fatalf("LockPath with surrounding whitespace: %v", err)
	}
	if first != repeated {
		t.Fatalf("equivalent generation paths differ: %q != %q", first, repeated)
	}
	otherDigest, err := LockPath(root, "example:echo", "1.0.0", "sha256:bbbb")
	if err != nil {
		t.Fatalf("LockPath for second digest: %v", err)
	}
	otherVersion, err := LockPath(root, "example:echo", "2.0.0", "sha256:aaaa")
	if err != nil {
		t.Fatalf("LockPath for second version: %v", err)
	}
	if first == otherDigest || first == otherVersion {
		t.Fatal("different generations share a lock path")
	}
	if filepath.Dir(first) != filepath.Join(root, ".pins") {
		t.Fatalf("lock path = %q, want path under %q", first, filepath.Join(root, ".pins"))
	}
}

func TestLockPathRejectsInvalidIdentity(t *testing.T) {
	root := t.TempDir()
	for _, identity := range [][3]string{
		{"", "1.0.0", "sha256:aaaa"},
		{"example:echo", "", "sha256:aaaa"},
		{"example:echo", "1.0.0", ""},
		{"example:echo\x00other", "1.0.0", "sha256:aaaa"},
	} {
		if _, err := LockPath(root, identity[0], identity[1], identity[2]); err == nil {
			t.Errorf("LockPath(%q, %q, %q) unexpectedly succeeded", identity[0], identity[1], identity[2])
		}
	}
	if _, err := LockPath("relative", "example:echo", "1.0.0", "sha256:aaaa"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("relative root error = %v, want ErrInvalidPath", err)
	}
}


func TestVersionLockPathMatchesApplicationStoreIdentityEncoding(t *testing.T) {
	root := t.TempDir()
	got, err := VersionLockPath(root, "example:echo", "1.0.0")
	if err != nil {
		t.Fatalf("VersionLockPath: %v", err)
	}
	key := sha256.Sum256([]byte("example:echo\x00" + "1.0.0"))
	want := filepath.Join(root, ".locks", hex.EncodeToString(key[:])+".lock")
	if got != want {
		t.Fatalf("VersionLockPath = %q, want %q", got, want)
	}

	spaced, err := VersionLockPath(root, " example:echo ", "1.0.0 ")
	if err != nil {
		t.Fatalf("VersionLockPath with padded identity: %v", err)
	}
	if spaced == got {
		t.Fatal("VersionLockPath normalized identity even though the application store hashes the original identity")
	}
}
