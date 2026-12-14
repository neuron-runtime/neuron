package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

const (
	transactionType    = "example:transaction"
	transactionVersion = "1.0.0"
	transactionDigestA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	transactionDigestB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func stageTransactionCandidate(t *testing.T, s *FileassemblyStore, digest string) string {
	t.Helper()
	stage, err := s.Stage()
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	final, err := s.InstalledDir(transactionType, transactionVersion, digest)
	if err != nil {
		t.Fatalf("InstalledDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stage, capabilityrt.ManifestFile), []byte(`{"metadata":{"name":"example:transaction"}}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	record := capabilityruntime.InstallRecord{
		Type:         transactionType,
		Version:      transactionVersion,
		Digest:       digest,
		Registry:     "local",
		RootDir:      final,
		ManifestPath: filepath.Join(final, capabilityrt.ManifestFile),
		ArtifactPath: final,
		Runtime: capabilityruntime.RuntimeSpec{
			Type:       capabilityrt.RuntimeKindProcess,
			Entrypoint: "run",
			Protocol:   capabilityrt.ProtocolJSONV1,
		},
	}
	if err := capabilityruntime.WriteInstallRecord(filepath.Join(stage, capabilityrt.InstallFile), record); err != nil {
		t.Fatalf("write install record: %v", err)
	}
	return stage
}

func TestCommitRejectsSymlinkedStageDirectory(t *testing.T) {
	s := newStore(t)
	stage := stageTransactionCandidate(t, s, transactionDigestA)
	alias := filepath.Join(s.Root(), ".tmp-alias")
	if err := os.Symlink(stage, alias); err != nil {
		t.Skipf("symlink creation is unavailable: %v", err)
	}
	defer os.Remove(alias)
	if _, err := s.Commit(context.Background(), alias, transactionType, transactionVersion, transactionDigestA); err == nil {
		t.Fatal("Commit accepted a symlinked staging directory")
	}
	if _, err := s.Get(context.Background(), transactionType, transactionVersion); !errors.Is(err, capabilityruntime.ErrNotFound) {
		t.Fatalf("Get after rejected symlinked stage = %v, want ErrNotFound", err)
	}
}

func TestReplaceActivatesNewDigestAndRetainsPreviousGeneration(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	first, err := s.Commit(ctx, stageTransactionCandidate(t, s, transactionDigestA), transactionType, transactionVersion, transactionDigestA)
	if err != nil {
		t.Fatalf("initial Commit: %v", err)
	}
	second, err := s.Replace(ctx, stageTransactionCandidate(t, s, transactionDigestB), transactionType, transactionVersion, transactionDigestB)
	if err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if second.Digest != transactionDigestB {
		t.Fatalf("Replace digest = %q, want %q", second.Digest, transactionDigestB)
	}

	active, err := s.Get(ctx, transactionType, transactionVersion)
	if err != nil {
		t.Fatalf("Get after Replace: %v", err)
	}
	if active.Digest != transactionDigestB {
		t.Fatalf("active digest = %q, want %q", active.Digest, transactionDigestB)
	}
	if _, err := os.Stat(first.RootDir); err != nil {
		t.Fatalf("previous immutable generation was removed: %v", err)
	}
	listed, err := s.List(ctx, transactionType)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listed) != 1 || listed[0].Digest != transactionDigestB {
		t.Fatalf("List = %+v, want only active digest %q", listed, transactionDigestB)
	}
}

func TestCommitRejectsDifferentActiveDigest(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if _, err := s.Commit(ctx, stageTransactionCandidate(t, s, transactionDigestA), transactionType, transactionVersion, transactionDigestA); err != nil {
		t.Fatalf("initial Commit: %v", err)
	}
	_, err := s.Commit(ctx, stageTransactionCandidate(t, s, transactionDigestB), transactionType, transactionVersion, transactionDigestB)
	if !errors.Is(err, capabilityruntime.ErrIntegrityConflict) {
		t.Fatalf("second Commit error = %v, want ErrIntegrityConflict", err)
	}
	active, err := s.Get(ctx, transactionType, transactionVersion)
	if err != nil {
		t.Fatalf("Get after conflicting Commit: %v", err)
	}
	if active.Digest != transactionDigestA {
		t.Fatalf("conflicting Commit changed active digest to %q", active.Digest)
	}
}

func TestReplaceWithInvalidCandidatePreservesActiveDigest(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if _, err := s.Commit(ctx, stageTransactionCandidate(t, s, transactionDigestA), transactionType, transactionVersion, transactionDigestA); err != nil {
		t.Fatalf("initial Commit: %v", err)
	}

	stage := stageTransactionCandidate(t, s, transactionDigestB)
	recordPath := filepath.Join(stage, capabilityrt.InstallFile)
	record, err := capabilityruntime.ReadInstallRecord(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	record.Digest = transactionDigestA // Deliberately contradict the requested candidate.
	if err := capabilityruntime.WriteInstallRecord(recordPath, *record); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Replace(ctx, stage, transactionType, transactionVersion, transactionDigestB); err == nil {
		t.Fatal("Replace accepted a candidate with mismatched install identity")
	}
	active, err := s.Get(ctx, transactionType, transactionVersion)
	if err != nil {
		t.Fatalf("Get after failed Replace: %v", err)
	}
	if active.Digest != transactionDigestA {
		t.Fatalf("failed Replace changed active digest to %q", active.Digest)
	}
}

func TestVersionLockAcquisitionRejectsAlreadyCanceledContext(t *testing.T) {
	s := newStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := s.withVersionLock(ctx, transactionType, transactionVersion, func() error {
		t.Fatal("lock callback ran with an already-canceled context")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("lock acquisition error = %v, want context.Canceled", err)
	}
}

func TestReadersObserveOnlyCompleteGenerationDuringReplacement(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if _, err := s.Commit(ctx, stageTransactionCandidate(t, s, transactionDigestA), transactionType, transactionVersion, transactionDigestA); err != nil {
		t.Fatalf("initial Commit: %v", err)
	}

	stop := make(chan struct{})
	errs := make(chan error, 8)
	var readers sync.WaitGroup
	for i := 0; i < 8; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				active, err := s.Get(ctx, transactionType, transactionVersion)
				if err != nil {
					select {
					case errs <- err:
					default:
					}
					return
				}
				if active.Digest != transactionDigestA && active.Digest != transactionDigestB {
					select {
					case errs <- fmt.Errorf("reader observed unexpected digest %q", active.Digest):
					default:
					}
					return
				}
			}
		}()
	}

	for i := 0; i < 20; i++ {
		digest := transactionDigestB
		if i%2 == 1 {
			digest = transactionDigestA
		}
		stage := stageTransactionCandidate(t, s, digest)
		if _, err := s.Replace(ctx, stage, transactionType, transactionVersion, digest); err != nil {
			_ = os.RemoveAll(stage)
			t.Fatalf("Replace iteration %d: %v", i, err)
		}
		_ = os.RemoveAll(stage)
	}
	close(stop)
	readers.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent reader observed an invalid state: %v", err)
	}
}

func TestVersionLockAcquisitionHonorsCancellation(t *testing.T) {
	s := newStore(t)
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s.withVersionLock(context.Background(), transactionType, transactionVersion, func() error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := s.withVersionLock(ctx, transactionType, transactionVersion, func() error { return nil })
	close(release)
	if err == nil {
		t.Fatal("lock acquisition succeeded with a canceled context")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("lock acquisition error = %v, want context.Canceled", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("release held lock: %v", err)
	}
}

// TestGenerationLeasePinsResolvedDigestAcrossReplacementAndRemoval verifies
// acquisition is atomic with activation and destructive removal respects leases.
func TestGenerationLeasePinsResolvedDigestAcrossReplacementAndRemoval(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	first, err := s.Commit(ctx, stageTransactionCandidate(t, s, transactionDigestA), transactionType, transactionVersion, transactionDigestA)
	if err != nil {
		t.Fatalf("initial Commit: %v", err)
	}
	lease, err := s.AcquireGeneration(ctx, transactionType, transactionVersion, transactionDigestA)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if got := lease.Installed().Digest; got != transactionDigestA {
		t.Fatalf("leased digest = %q, want %q", got, transactionDigestA)
	}

	if _, err := s.Replace(ctx, stageTransactionCandidate(t, s, transactionDigestB), transactionType, transactionVersion, transactionDigestB); err != nil {
		t.Fatalf("Replace while old generation is leased: %v", err)
	}
	if _, err := os.Stat(first.RootDir); err != nil {
		t.Fatalf("replacement removed leased generation: %v", err)
	}

	removeCtx, cancel := context.WithTimeout(ctx, 120*time.Millisecond)
	defer cancel()
	if err := s.Remove(removeCtx, transactionType, transactionVersion); err == nil {
		t.Fatal("Remove succeeded while a generation lease was held")
	}
	if _, err := os.Stat(first.RootDir); err != nil {
		t.Fatalf("failed Remove deleted leased generation: %v", err)
	}

	if err := lease.Close(); err != nil {
		t.Fatalf("close generation lease: %v", err)
	}
	if err := s.Remove(context.Background(), transactionType, transactionVersion); err != nil {
		t.Fatalf("Remove after lease release: %v", err)
	}
	if _, err := os.Stat(first.RootDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("generation still exists after successful Remove: stat error = %v", err)
	}
}
