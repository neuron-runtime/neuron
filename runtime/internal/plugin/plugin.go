// Package plugin adapts frozen executor artifacts into Xiron Engine's
// in-process Executor contract. A ResolvedExecutor is hosted
// by a provider (process, wasm) selected by the artifact's declared runtime kind.
//
// The plugin package is the boundary between the frozen executor set
// persisted with a registered assembly and the providers in
// runtime/internal/mechanism. It owns no process, socket, or WASM machinery itself;
// it only maps a ResolvedExecutor to a provider instance.
package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/xiron-runtime/xiron/runtime/internal/contracts"
	"github.com/xiron-runtime/xiron/runtime/internal/mechanism"
	"github.com/xiron-runtime/xiron/runtime/internal/mechanism/process"
	"github.com/xiron-runtime/xiron/runtime/internal/mechanism/wasm"
	"github.com/xiron-runtime/xiron/shared/runtimepin"
	core "github.com/xiron-runtime/xiron/shared/types/core"
	executor "github.com/xiron-runtime/xiron/shared/types/executor"
	"github.com/xiron-runtime/xiron/shared/types/provider"
)

// DecodeResolvedExecutors extracts the frozen executor set
// from the opaque ExecutionConfigurations payload stored on a
// RegisteredAssembly. The payload is JSON-round-tripped so it works for both
// typed values and values re-read from disk as map[string]any.
//
// Only the frozen set crosses the module boundary today; every other
// configuration key stays opaque to the runtime. The key itself comes from
// shared so the CLI that writes it and the runtime that reads it cannot drift
// apart.
func DecodeResolvedExecutors(payload any) ([]executor.ResolvedExecutor, error) {
	if payload == nil {
		return nil, nil
	}

	buf, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal execution configurations: %w", err)
	}

	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(buf, &envelope); err != nil {
		return nil, fmt.Errorf("decode execution configurations: %w", err)
	}

	raw, ok := envelope[executor.ResolvedExecutorsKey]
	if !ok {
		return nil, nil
	}

	var resolved []executor.ResolvedExecutor
	if err := json.Unmarshal(raw, &resolved); err != nil {
		return nil, fmt.Errorf("decode %s: %w", executor.ResolvedExecutorsKey, err)
	}
	return resolved, nil
}

// sharedRuntimes provides the process-wide set of providers. It is created once
// because the WASM provider owns process-global compiled-module state that must
// be shared by every adapter (see mechanism/wasm), and the process provider
// tracks its worker pools by executor identity.
var sharedRuntimes = sync.OnceValues(func() (*mechanism.Registry, error) {
	reg := mechanism.New()

	wm, err := wasm.New()
	if err != nil {
		return nil, fmt.Errorf("initialize wasm provider: %w", err)
	}
	if err := reg.Register(wm); err != nil {
		return nil, err
	}

	proc := process.New(slog.Default())
	if err := reg.Register(proc); err != nil {
		return nil, err
	}

	return reg, nil
})

// RegisterResolvedExecutors registers a runtime adapter for every
// frozen type that does not already have an in-process executor
// (core executors win). The adapter is chosen by the capability
// runtime's runtime kind.
func RegisterResolvedExecutors(reg contracts.ExecutorRegistry, resolved []executor.ResolvedExecutor) error {
	for _, r := range resolved {
		if _, err := reg.Resolve(core.ExecutorType(r.Type)); err == nil {
			// Core in-process executor already registered; prefer it.
			continue
		}
		adapter, err := NewAdapter(r)
		if err != nil {
			return fmt.Errorf("create executor for %s: %w", r.Type, err)
		}
		if err := reg.Register(core.ExecutorType(r.Type), adapter); err != nil {
			return fmt.Errorf("register executor for %s: %w", r.Type, err)
		}
	}
	return nil
}

// storeRoot is the executor store directory, configured at daemon
// startup via --executor-store. It is used to resolve the installed
// artifact directory from a frozen record's artifact identity (type, version,
// digest). The frozen record deliberately carries no host-specific paths.
var storeRoot string

// failedCloseLeases deliberately keeps generation pins reachable for the
// lifetime of the process when provider shutdown cannot confirm worker exit.
// Without a strong reference, the os.File finalizer could eventually close the
// lock descriptor and release protection while an orphaned worker still runs.
var failedCloseLeases = struct {
	sync.Mutex
	leases []retainedGenerationLease
}{}

type retainedGenerationLease struct {
	typ   string
	lease *runtimepin.GenerationLease
	err   error
}

func retainFailedCloseLease(typ string, lease *runtimepin.GenerationLease, cause error) {
	if lease == nil {
		return
	}
	failedCloseLeases.Lock()
	failedCloseLeases.leases = append(failedCloseLeases.leases, retainedGenerationLease{
		typ: typ, lease: lease, err: cause,
	})
	failedCloseLeases.Unlock()
	slog.Error("retaining executor generation lease after provider shutdown failure",
		"executor", typ, "error", cause)
}

// SetStoreRoot configures the executor store directory used to
// resolve installed artifact paths. It is called once at daemon startup.
func SetStoreRoot(root string) {
	storeRoot = root
}

// NewAdapter builds the runtime adapter matching a frozen executor's
// runtime kind. It rejects kinds this build cannot host. An empty kind
// defaults to the process backend (the original executor model).
func NewAdapter(resolved executor.ResolvedExecutor) (contracts.Executor, error) {
	reg, err := sharedRuntimes()
	if err != nil {
		return nil, err
	}

	kind := resolved.Runtime.Type
	if kind == "" {
		kind = executor.RuntimeKindProcess
	}

	protocol := resolved.Runtime.Protocol
	if protocol == "" {
		// Legacy executors that omit the protocol declaration speak
		// the JSON transport. Explicitly declaring it keeps Start unambiguous.
		protocol = executor.ProtocolJSONV1
	}

	// Validate provider selection before acquiring a generation lease. Invalid
	// frozen runtime kinds must report their compatibility error, not a
	// misleading missing-install or missing-version error.
	if _, err := reg.Select(provider.Spec{
		Type: resolved.Type, Version: resolved.ResolvedVersion,
		RuntimeKind: kind, Protocol: protocol,
	}); err != nil {
		return nil, fmt.Errorf("executor %s: %w", resolved.Type, err)
	}

	// Resolve the installed artifact directory from the frozen record's
	// artifact identity and the configured store root.
	if storeRoot == "" {
		return nil, fmt.Errorf("executor %s: executor store root is not configured", resolved.Type)
	}
	leaseCtx, cancelLease := context.WithTimeout(context.Background(), 30*time.Second)
	lease, err := runtimepin.AcquireGeneration(leaseCtx, storeRoot, resolved.Type, resolved.ResolvedVersion, resolved.Digest)
	cancelLease()
	if err != nil {
		return nil, fmt.Errorf("executor %s: acquire frozen generation %s@%s (%s): %w", resolved.Type, resolved.ResolvedVersion, resolved.Digest, resolved.Type, err)
	}
	installedDir := lease.RootDir
	entrypoint := resolved.Runtime.Entrypoint
	if entrypoint == "" {
		_ = lease.Close()
		return nil, fmt.Errorf("executor %s: frozen runtime has no entrypoint", resolved.Type)
	}
	entrypoint, err = runtimepin.ResolveEntrypoint(installedDir, entrypoint)
	if err != nil {
		_ = lease.Close()
		return nil, fmt.Errorf("executor %s: frozen entrypoint %q: %w", resolved.Type, resolved.Runtime.Entrypoint, err)
	}

	spec := provider.Spec{
		Type:                resolved.Type,
		Version:             resolved.ResolvedVersion,
		Digest:              resolved.Digest,
		RuntimeKind:         kind,
		Protocol:            protocol,
		Entrypoint:          entrypoint,
		RootDir:             installedDir,
		GenerationStoreRoot: storeRoot,
		MaxWorkers:          resolved.Runtime.MaxWorkers,
		AcquireGenerationPin: func(ctx context.Context) (io.Closer, error) {
			return lease.ForkShared(ctx)
		},
	}

	inst, err := reg.Start(context.Background(), spec)
	if err != nil {
		_ = lease.Close()
		return nil, fmt.Errorf("executor %s: %w", resolved.Type, err)
	}

	return &instanceAdapter{instance: inst, typ: resolved.Type, lease: lease}, nil
}

// CloseSharedRuntimes releases the resources the executor backends hold
// for the whole process, and is the last step of a graceful Xiron Engine shutdown.
//
// Instances stop first, because that is where each of them gives up its own
// reference on the backend instance it used. What remains is the state a backend
// keeps with no per-instance handle: the process backend's worker pools, and the
// WASM backend's compiled-module cache and sandbox runtime, which is created once
// and cannot be recreated after being closed. Leaving that state behind would keep
// worker processes alive after the daemon that owned them is gone.
func CloseSharedRuntimes(ctx context.Context) error {
	reg, err := sharedRuntimes()
	if err != nil {
		return err
	}
	return reg.Close(ctx)
}

// instanceAdapter bridges a provider.Instance (provider contract) onto the
// contracts.Executor interface consumed by Xiron Engine's execution engine.
// It maps the engine's ExecutionContext to a executor.Request and back.
type instanceAdapter struct {
	instance  provider.Instance
	typ       string
	lease     *runtimepin.GenerationLease
	mu        sync.Mutex
	active    sync.WaitGroup
	closing   bool
	closeOnce sync.Once
	closeErr  error
}

// Execute runs one execution through the runtime-backed instance.
//
// A runtime's suspend response is an outcome, not a failure: it is mapped into
// CapabilityOutcome.Suspend so the engine can enter its durable wait instead of
// completing an empty result. Result and error behavior is unchanged.
func (a *instanceAdapter) Execute(ctx context.Context, execution contracts.ExecutionContext) (contracts.CapabilityOutcome, error) {
	a.mu.Lock()
	if a.closing {
		a.mu.Unlock()
		return contracts.CapabilityOutcome{}, fmt.Errorf("executor %s: instance is closing", a.typ)
	}
	a.active.Add(1)
	a.mu.Unlock()
	defer a.active.Done()

	// Store attempt_id and logical_operation_id in the context so the
	// worker can populate them on the gRPC ExecuteRequest. The values must be
	// plain strings: the worker reads them with a string type assertion, so
	// storing a named core.ID directly would send empty identity fields.
	ctx = context.WithValue(ctx, "xiron:attempt_id", string(execution.AttemptID))
	ctx = context.WithValue(ctx, "xiron:logical_operation_id", string(execution.LogicalOperationID))

	var resume *executor.ResumeInput
	if execution.Resume != nil {
		// Payload is derived from Params, the single authority for resume input.
		resume = &executor.ResumeInput{
			Cause:      string(execution.Resume.Cause),
			SignalName: execution.Resume.SignalName,
			DeliveryID: execution.Resume.DeliveryID,
			Payload:    execution.Params,
		}
	}
	req := &executor.Request{Params: execution.Params, Resume: resume}
	resp, err := a.instance.Execute(ctx, req)
	if err != nil {
		return contracts.CapabilityOutcome{}, fmt.Errorf("executor %s: %w", a.typ, err)
	}
	if resp.Error != "" {
		return contracts.CapabilityOutcome{}, fmt.Errorf("executor %s: %s", a.typ, resp.Error)
	}
	if resp.Suspend != nil {
		suspend, err := process.MapSuspend(resp.Suspend)
		if err != nil {
			return contracts.CapabilityOutcome{}, fmt.Errorf("executor %s: %w", a.typ, err)
		}
		return contracts.CapabilityOutcome{Suspend: suspend}, nil
	}
	return contracts.CapabilityOutcome{Result: resp.Result}, nil
}

// Close releases the runtime-backed instance.
func (a *instanceAdapter) Close() error {
	a.closeOnce.Do(func() {
		// Prevent new Execute calls before waiting. Add and the closing check
		// share mu, so no WaitGroup Add can race with Wait below.
		a.mu.Lock()
		a.closing = true
		a.mu.Unlock()

		// Stop the provider first so cancellable in-flight requests can return.
		if a.instance != nil {
			a.closeErr = a.instance.Close(context.Background())
		}
		// Legacy one-shot providers have no instance-level cancellation hook.
		// Keep the generation pinned until every active Execute has returned.
		a.active.Wait()
		// A provider close failure means process termination is unconfirmed.
		// Keep the lease held in that case so collection cannot remove artifacts
		// that a surviving worker might still access.
		if a.closeErr != nil {
			// Keep a strong process-lifetime reference. Otherwise the lease's
			// os.File finalizer could release the OS lock after this adapter is
			// collected, even though worker termination was not confirmed.
			retainFailedCloseLease(a.typ, a.lease, a.closeErr)
		} else if a.lease != nil {
			if err := a.lease.Close(); err != nil {
				a.closeErr = errors.Join(a.closeErr, err)
			}
		}
	})
	return a.closeErr
}
