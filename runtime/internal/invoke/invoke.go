// Package invoke implements one-shot direct invocation of an Executor
// (`xiron-engine --invoke`).
//
// It is the child process behind `xiron run -c`: the CLI and Xiron Engine are
// separate Go modules, so the CLI cannot host a provider in-process and instead
// hands the invocation target to a short-lived Xiron Engine process. The child
// reads a single executor.InvokeRequest from stdin: a built-in core
// runtime is resolved from the core registry and executed in-process, while an
// installed artifact is hosted through the same provider registry Assembly
// execution uses. It writes a single executor.InvokeResponse to
// stdout.
package invoke

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/xiron-runtime/xiron/runtime/internal/contracts"
	"github.com/xiron-runtime/xiron/runtime/internal/plugin"
	"github.com/xiron-runtime/xiron/runtime/internal/registry"
	"github.com/xiron-runtime/xiron/shared/types/builtins"
	core "github.com/xiron-runtime/xiron/shared/types/core"
	executor "github.com/xiron-runtime/xiron/shared/types/executor"
)

// shutdownTimeout bounds the release of the provider backends after a single
// invocation, so a backend that hangs on close cannot keep the one-shot process
// alive indefinitely.
const shutdownTimeout = 10 * time.Second

// unsupportedSuspendOutcome is the explicit answer to a capability that
// suspends during a one-shot invocation. InvokeResponse has no suspend field and
// a one-shot process has no wait lifecycle to enter, so an empty success would
// hide the handoff the capability asked for.
const unsupportedSuspendOutcome = "unsupported_suspend_outcome: one-shot invocation cannot represent a suspend result"

// Run performs exactly one direct invocation. It always writes exactly one
// InvokeResponse to out — even when the request cannot be decoded or the
// invocation fails — so the parent CLI can render a structured error. It
// returns a non-nil error to signal a non-zero exit; diagnostics go to stderr.
//
// storeRoot is the executor store root the artifact was installed
// into; it is a property of the host, not the request.
//
// policy bounds the built-in executors; it is a property of the host
// as well, because it describes what the machine running the invocation is
// willing to let a capability reach.
func Run(ctx context.Context, storeRoot string, policy builtins.Policy, in io.Reader, out io.Writer) error {
	req, err := decode(in)
	if err != nil {
		_ = write(out, &executor.InvokeResponse{Error: err.Error()})
		return err
	}

	// The process provider spawns worker processes, and the WASM provider owns
	// process-global state. A one-shot child must release them instead of
	// leaving workers orphaned behind a process that has already exited.
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := plugin.CloseSharedRuntimes(closeCtx); err != nil {
			slog.Warn("close executor backends", slog.String("error", err.Error()))
		}
	}()

	resp := Invoke(ctx, storeRoot, policy, req)
	if err := write(out, resp); err != nil {
		return err
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	return nil
}

// Invoke hosts the request's Executor and executes it once. A
// request carrying CoreType executes the built-in in-process runtime from the
// core registry; otherwise the frozen artifact is hosted through the provider
// registry. Failures — an unknown runtime, a missing installed artifact, a
// missing provider, or a runtime error — are returned as a structured error
// response, never as a panic, so the parent always receives a parseable
// document.
//
// The policy bounds the built-in executors the request may address.
func Invoke(ctx context.Context, storeRoot string, policy builtins.Policy, req executor.InvokeRequest) *executor.InvokeResponse {
	if req.CoreType != "" {
		return invokeCore(ctx, policy, req)
	}

	plugin.SetStoreRoot(storeRoot)

	adapter, err := plugin.NewAdapter(req.Executor)
	if err != nil {
		return &executor.InvokeResponse{Error: err.Error()}
	}
	defer func() {
		if closer, ok := adapter.(contracts.ExecutorCloser); ok {
			_ = closer.Close()
		}
	}()

	outcome, err := adapter.Execute(ctx, contracts.ExecutionContext{
		Params: req.Params,
		Logger: contracts.NopLogger{},
	})
	if err != nil {
		return &executor.InvokeResponse{Error: err.Error()}
	}
	return outcomeResponse(outcome)
}

// invokeCore resolves a built-in core executor from the same core
// registry Assembly execution uses and executes it once in-process. No store,
// provider, or installed artifact is involved; an unknown core name is
// reported as a structured error.
func invokeCore(ctx context.Context, policy builtins.Policy, req executor.InvokeRequest) *executor.InvokeResponse {
	reg := registry.New()
	if err := reg.RegisterCoreRuntimes(policy); err != nil {
		return &executor.InvokeResponse{Error: err.Error()}
	}
	defer func() {
		if err := reg.Close(); err != nil {
			slog.Warn("close core executors", slog.String("error", err.Error()))
		}
	}()

	runtime, err := reg.Resolve(core.ExecutorType(req.CoreType))
	if err != nil {
		return &executor.InvokeResponse{Error: err.Error()}
	}

	outcome, err := runtime.Execute(ctx, contracts.ExecutionContext{
		Params: req.Params,
		Logger: contracts.NopLogger{},
	})
	if err != nil {
		return &executor.InvokeResponse{Error: err.Error()}
	}
	return outcomeResponse(outcome)
}

// outcomeResponse maps one capability outcome onto the one-shot invoke response.
// A suspend is rejected explicitly because this response cannot represent one;
// an ordinary outcome keeps its result unchanged.
func outcomeResponse(outcome contracts.CapabilityOutcome) *executor.InvokeResponse {
	if outcome.Suspend != nil {
		return &executor.InvokeResponse{Error: unsupportedSuspendOutcome}
	}
	return &executor.InvokeResponse{Result: outcome.Result}
}

func decode(in io.Reader) (executor.InvokeRequest, error) {
	var req executor.InvokeRequest
	if err := json.NewDecoder(in).Decode(&req); err != nil {
		return req, fmt.Errorf("decode invoke request: %w", err)
	}
	return req, nil
}

func write(out io.Writer, resp *executor.InvokeResponse) error {
	buf, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("encode invoke response: %w", err)
	}
	if _, err := out.Write(append(buf, '\n')); err != nil {
		return fmt.Errorf("write invoke response: %w", err)
	}
	return nil
}
