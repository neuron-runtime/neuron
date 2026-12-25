package process

import (
	"fmt"
	"time"

	v1 "github.com/xiron-runtime/xiron/shared/protocol/executor/v1"
	executor "github.com/xiron-runtime/xiron/shared/types/executor"

	"github.com/xiron-runtime/xiron/runtime/internal/contracts"
	executionmodel "github.com/xiron-runtime/xiron/runtime/internal/execution"
)

// This file maps the untrusted gRPC suspend/resume extension onto the engine's
// typed outcome. The gRPC runtime is arbitrary code: a suspend outcome is data
// to validate, never a permission or a successful result. All validation lives
// in executor.ValidateSuspend (shared with the WASM transport) so there is
// one authoritative shape/size check at the transport boundary.

// MapSuspend is the single authoritative mapping from the transport-neutral
// executor.Suspend wire value to the engine-facing typed suspend. Every
// transport adapter calls it, so untrusted metadata validation and deadline
// conversion are defined once rather than duplicated per transport.
// deadline_unix_ms becomes a *time.Time WaitUntil; zero means no deadline and
// yields nil. A nil wire value maps to a nil typed value.
func MapSuspend(wire *executor.Suspend) (*contracts.CapabilitySuspend, error) {
	if wire == nil {
		return nil, nil
	}
	if err := executor.ValidateSuspend(wire); err != nil {
		return nil, err
	}

	out := &contracts.CapabilitySuspend{
		CorrelationKey: wire.CorrelationKey,
		WaitType:       executionmodel.WaitType(wire.WaitType),
		ExpectedSignal: wire.ExpectedSignal,
		PayloadSchema:  wire.PayloadSchema,
	}
	if wire.DeadlineUnixMs > 0 {
		until := time.UnixMilli(wire.DeadlineUnixMs).UTC()
		out.WaitUntil = &until
	}
	return out, nil
}

// mapSuspendOutcome adapts a proto SuspendOutcome to the wire value consumed by
// MapSuspend. Signal waits may carry a positive deadline as a bound; timer waits
// require one. All validation and typed conversion live in MapSuspend.
func mapSuspendOutcome(src *v1.SuspendOutcome) (*contracts.CapabilitySuspend, error) {
	if src == nil {
		return nil, nil
	}

	wire := &executor.Suspend{
		CorrelationKey: src.CorrelationKey,
		WaitType:       src.WaitType,
		ExpectedSignal: src.ExpectedSignal,
		DeadlineUnixMs: src.DeadlineUnixMs,
		PayloadSchema:  src.PayloadSchema,
	}
	return MapSuspend(wire)
}

// suspendToWire renders the typed suspend into the additive JSON-envelope
// value carried on executor.Response. Deriving the wire value from the
// typed suspend keeps one authoritative representation of the executor's
// metadata inside this transport.
func suspendToWire(src *contracts.CapabilitySuspend) *executor.Suspend {
	if src == nil {
		return nil
	}
	out := &executor.Suspend{
		CorrelationKey: src.CorrelationKey,
		WaitType:       string(src.WaitType),
		ExpectedSignal: src.ExpectedSignal,
		PayloadSchema:  src.PayloadSchema,
	}
	if src.WaitUntil != nil {
		out.DeadlineUnixMs = src.WaitUntil.UnixMilli()
	}
	return out
}

// rejectSuspendWithOutput enforces the mutual-exclusion rule on the gRPC
// ExecuteResponse: a suspend cannot be combined with a non-empty result or a
// controlled error. Such a response is malformed and must fail closed rather
// than silently drop either side.
func rejectSuspendWithOutput(resp *v1.ExecuteResponse) error {
	if resp == nil || resp.Suspend == nil {
		return nil
	}
	if len(resp.Result) != 0 || resp.Error != "" {
		return fmt.Errorf("invalid_suspend_outcome: suspend must not be combined with a non-empty result or error")
	}
	return nil
}

// resumeToProto maps the additive JSON resume input onto the gRPC ResumeInput.
// The shared validator bounds untrusted metadata before it crosses into the
// runtime, and the payload values are converted with the existing Value mapper
// so resume payloads use the same encoding as ordinary params.
func resumeToProto(src *executor.ResumeInput) (*v1.ResumeInput, error) {
	if src == nil {
		return nil, nil
	}
	if err := executor.ValidateResumeInput(src); err != nil {
		return nil, err
	}

	out := &v1.ResumeInput{
		Cause:      src.Cause,
		SignalName: src.SignalName,
		DeliveryId: src.DeliveryID,
		Payload:    make(map[string]*v1.Value, len(src.Payload)),
	}
	for k, v := range src.Payload {
		out.Payload[k] = makeProtoValue(v)
	}
	return out, nil
}
