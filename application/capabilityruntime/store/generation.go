package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
	"github.com/neuron-runtime/neuron/shared/runtimepin"
)

// GenerationLease holds a shared cross-process pin for one immutable installed
// generation. The lease must remain open for as long as any consumer can access
// Installed().RootDir.
type GenerationLease struct {
	installed *capabilityruntime.Installed
	pin       *runtimepin.Lock
}

// Installed returns the immutable generation protected by this lease.
func (l *GenerationLease) Installed() *capabilityruntime.Installed {
	if l == nil {
		return nil
	}
	return l.installed
}

// Close releases the generation pin. It is safe to call Close more than once.
func (l *GenerationLease) Close() error {
	if l == nil || l.pin == nil {
		return nil
	}
	return l.pin.Close()
}

// Acquire resolves the active generation and pins it before releasing the
// per-version activation lock. Replace cannot switch the active pointer between
// resolution and pin acquisition. Callers must retain the lease until their
// final access to the generation has completed.
func (s *FileassemblyStore) Acquire(ctx context.Context, typ, version string) (*GenerationLease, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var installed *capabilityruntime.Installed
	var pin *runtimepin.Lock
	err := s.withVersionLock(ctx, typ, version, func() error {
		var err error
		installed, err = s.getActiveLocked(ctx, typ, version)
		if err != nil {
			return err
		}
		pin, err = s.AcquireGenerationPin(ctx, typ, version, installed.Digest, runtimepin.Shared)
		if err != nil {
			return fmt.Errorf("pin active capability runtime generation %s: %w", installed.Digest, err)
		}
		return nil
	})
	if err != nil {
		if pin != nil {
			_ = pin.Close()
		}
		return nil, err
	}
	if installed == nil || pin == nil {
		return nil, errors.New("capability runtime generation acquisition completed without an installed generation or pin")
	}
	return &GenerationLease{installed: installed, pin: pin}, nil
}
