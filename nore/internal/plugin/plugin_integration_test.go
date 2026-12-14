package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/neuron-runtime/neuron/nore/internal/contracts"
	"github.com/neuron-runtime/neuron/nore/internal/registry"
	"github.com/neuron-runtime/neuron/shared/runtimepin"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
	core "github.com/neuron-runtime/neuron/shared/types/core"
	"github.com/neuron-runtime/neuron/shared/types/provider"
)

const (
	echoSourceDir = "../../../examples/capability-runtimes/echo"
	spinSourceDir = "testdata/spin"
)

// fixtures are compiled exactly once per test binary (see TestMain) so the
// suite spends most of its time executing, not rebuilding modules.
const pluginTestDigest = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

var fixtures struct {
	native, wasm, spin string
}

func buildGo(srcDir, out string, env []string) error {
	cmd := exec.Command("go", "build", "-C", srcDir, "-o", out, ".")
	cmd.Env = append(os.Environ(), append([]string{"GOWORK=off"}, env...)...)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go build (%s): %v\n%s", out, err, stderr.String())
	}
	return nil
}

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "neuron-plugin-fixtures-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	nativeName := "echo"
	if filepath.Separator == '\\' {
		nativeName += ".exe"
	}
	steps := []struct {
		src string
		out string
		env []string
	}{
		{echoSourceDir, filepath.Join(dir, nativeName), nil},
		{echoSourceDir, filepath.Join(dir, "echo.wasm"), []string{"GOOS=wasip1", "GOARCH=wasm"}},
		{spinSourceDir, filepath.Join(dir, "spin.wasm"), []string{"GOOS=wasip1", "GOARCH=wasm"}},
	}
	for _, s := range steps {
		if err := buildGo(s.src, s.out, s.env); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	fixtures.native = filepath.Join(dir, nativeName)
	fixtures.wasm = filepath.Join(dir, "echo.wasm")
	fixtures.spin = filepath.Join(dir, "spin.wasm")

	// Create a mock capability runtime store layout for tests.
	// Layout: <storeRoot>/<type-path>/<version>/<digest>/<entrypoint>
	testDigestDir := strings.TrimPrefix(pluginTestDigest, "sha256:")
	storeRoot := filepath.Join(dir, "store")
	writeFixtureInstallRecord := func(dir, typ string) error {
		record := struct {
			Type    string `json:"type"`
			Version string `json:"version"`
			Digest  string `json:"digest"`
		}{Type: typ, Version: "1.0.0", Digest: pluginTestDigest}
		data, err := json.Marshal(record)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, capabilityrt.InstallFile), data, 0o644)
	}
	// Process runtime: example:echo -> example/echo
	processDir := filepath.Join(storeRoot, "example", "echo", "1.0.0", testDigestDir)
	if err := os.MkdirAll(processDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := copyFile(fixtures.native, filepath.Join(processDir, nativeName)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := writeFixtureInstallRecord(processDir, "example:echo"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// WASM runtime: example:echo-wasm -> example/echo-wasm
	wasmDir := filepath.Join(storeRoot, "example", "echo-wasm", "1.0.0", testDigestDir)
	if err := os.MkdirAll(wasmDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := copyFile(fixtures.wasm, filepath.Join(wasmDir, "echo.wasm")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := writeFixtureInstallRecord(wasmDir, "example:echo-wasm"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// Configure the plugin package to use our mock store.
	SetStoreRoot(storeRoot)

	code := m.Run()

	// The providers keep process-global state -- the process provider's worker
	// pools and the WASM provider's sandbox runtime -- that outlives any single
	// test, so the whole set is released once when the process is done with them.
	if reg, regerr := sharedRuntimes(); regerr == nil {
		_ = reg.Close(context.Background())
	}
	os.Exit(code)
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o755)
}

// resolvedCapabilityRuntime builds a frozen ResolvedCapabilityRuntime whose runtime kind and
// declared protocol reflect the transport the fixture actually speaks. The
// echo/echo-wasm fixtures speak the legacy stdin/stdout JSON protocol, so they
// declare neuron/capability-runtime-v1-json (see ProtocolJSONV1).
func resolvedCapabilityRuntime(t *testing.T, typ, entrypoint, runtimeKind string) capabilityrt.ResolvedCapabilityRuntime {
	t.Helper()
	return capabilityrt.ResolvedCapabilityRuntime{
		Type:             typ,
		RequestedVersion: "1.0.0",
		ResolvedVersion:  "1.0.0",
		Registry:         "local",
		Digest:           pluginTestDigest,
		Runtime: capabilityrt.RuntimeInfo{
			Type:       runtimeKind,
			Protocol:   capabilityrt.ProtocolJSONV1,
			Entrypoint: entrypoint,
		},
	}
}

func echoResolved(t *testing.T, typ, kind string) capabilityrt.ResolvedCapabilityRuntime {
	t.Helper()
	entry := fixtures.wasm
	if kind == "" || kind == capabilityrt.RuntimeKindProcess {
		entry = fixtures.native
	}
	return resolvedCapabilityRuntime(t, typ, filepath.Base(entry), kind)
}

func executionContext(input map[string]any) contracts.ExecutionContext {
	return contracts.ExecutionContext{
		ExecutionID:   "exec-1",
		CorrelationID: "corr-1",
		Capability: core.Capability{
			Metadata: core.Metadata{Name: "echo", Version: "1.0.0"},
			Type:     "example:echo",
		},
		Params: input,
	}
}

func assertEchoOutput(t *testing.T, got map[string]any, expectedType string) {
	t.Helper()

	if got["type"] != expectedType {
		t.Errorf("output.type = %v, want %s", got["type"], expectedType)
	}
	if got["protocol"] != capabilityrt.ProtocolJSONV1 {
		t.Errorf("output.protocol = %v, want %s", got["protocol"], capabilityrt.ProtocolJSONV1)
	}
	if got["version"] != "1.0.0" {
		t.Errorf("output.version = %v, want 1.0.0", got["version"])
	}
	if got["value"] != "hello" {
		t.Errorf("output.value = %v, want hello", got["value"])
	}
}

func TestRegisterResolvedCapabilityRuntimesDispatch(t *testing.T) {
	cases := []struct {
		name string
		kind string
		res  capabilityrt.ResolvedCapabilityRuntime
	}{
		{"process", capabilityrt.RuntimeKindProcess, echoResolved(t, "example:echo", capabilityrt.RuntimeKindProcess)},
		{"process_implicit_default", "", echoResolved(t, "example:echo", "")},
		{"wasm", capabilityrt.RuntimeKindWasm, echoResolved(t, "example:echo-wasm", capabilityrt.RuntimeKindWasm)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Dispatch through the public registry path.
			reg := registry.New()
			if err := RegisterResolvedCapabilityRuntimes(reg, []capabilityrt.ResolvedCapabilityRuntime{tc.res}); err != nil {
				t.Fatalf("RegisterResolvedCapabilityRuntimes: %v", err)
			}
			ex, err := reg.Resolve(core.CapabilityRuntimeType(tc.res.Type))
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if ex == nil {
				t.Fatal("resolved capability runtime is nil")
			}
			defer closeIfCloser(t, ex)
		})
	}
}

func TestNewAdapterRejectsUnknownRuntime(t *testing.T) {
	res := capabilityrt.ResolvedCapabilityRuntime{
		Type:    "example:echo",
		Runtime: capabilityrt.RuntimeInfo{Type: "container", Entrypoint: "echo"},
	}
	_, err := NewAdapter(res)
	if err == nil {
		t.Fatal("expected error for unsupported runtime kind")
	}
	if !strings.Contains(err.Error(), "no provider registered") {
		t.Errorf("error = %q, want unsupported runtime kind", err)
	}
}

func TestProcessCapabilityRuntimeRoundTripWithEnv(t *testing.T) {
	adapter, err := NewAdapter(echoResolved(t, "example:echo", capabilityrt.RuntimeKindProcess))
	if err != nil {
		t.Fatal(err)
	}
	defer closeIfCloser(t, adapter)

	got, err := adapter.Execute(context.Background(), executionContext(map[string]any{"value": "hello"}))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	assertEchoOutput(t, got.Result, "example:echo")
}

func TestWasmCapabilityRuntimeRoundTripWithEnv(t *testing.T) {
	adapter, err := NewAdapter(echoResolved(t, "example:echo-wasm", capabilityrt.RuntimeKindWasm))
	if err != nil {
		t.Fatal(err)
	}
	defer closeIfCloser(t, adapter)

	got, err := adapter.Execute(context.Background(), executionContext(map[string]any{"value": "hello"}))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	assertEchoOutput(t, got.Result, "example:echo-wasm")
}

func TestAdaptersSurfaceControlledError(t *testing.T) {
	for _, tc := range []struct {
		name string
		res  capabilityrt.ResolvedCapabilityRuntime
	}{
		{"process", echoResolved(t, "example:echo", capabilityrt.RuntimeKindProcess)},
		{"wasm", echoResolved(t, "example:echo-wasm", capabilityrt.RuntimeKindWasm)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapter, err := NewAdapter(tc.res)
			if err != nil {
				t.Fatal(err)
			}
			defer closeIfCloser(t, adapter)

			_, err = adapter.Execute(context.Background(), executionContext(map[string]any{"error": "boom"}))
			if err == nil {
				t.Fatal("expected controlled error from capability runtime")
			}
			if !strings.Contains(err.Error(), "boom") {
				t.Errorf("error = %q, want boom", err)
			}
		})
	}
}

func TestAdapterMissingEntrypoint(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind string
	}{
		{"process", capabilityrt.RuntimeKindProcess},
		{"wasm", capabilityrt.RuntimeKindWasm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := resolvedCapabilityRuntime(t, "example:echo", "does-not-exist", tc.kind)
			if _, err := NewAdapter(res); err == nil {
				t.Fatal("expected error for missing entrypoint")
			}
		})
	}
}

func TestDecodeResolvedCapabilityRuntimesNil(t *testing.T) {
	got, err := DecodeResolvedCapabilityRuntimes(nil)
	if err != nil {
		t.Fatalf("DecodeResolvedCapabilityRuntimes: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("got %d capability runtimes, want 0", len(got))
	}
}

func TestDecodeResolvedCapabilityRuntimesRoundTrip(t *testing.T) {
	res := echoResolved(t, "example:echo", capabilityrt.RuntimeKindProcess)
	payload := map[string]any{capabilityrt.ResolvedCapabilityRuntimesKey: []any{
		map[string]any{
			"type":             res.Type,
			"requestedVersion": res.RequestedVersion,
			"resolvedVersion":  res.ResolvedVersion,
			"registry":         res.Registry,
			"runtime": map[string]any{
				"type":       res.Runtime.Type,
				"protocol":   res.Runtime.Protocol,
				"entrypoint": res.Runtime.Entrypoint,
			},
		},
	}}

	got, err := DecodeResolvedCapabilityRuntimes(payload)
	if err != nil {
		t.Fatalf("DecodeResolvedCapabilityRuntimes: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d capability runtimes, want 1", len(got))
	}
	if got[0].Type != res.Type || got[0].Runtime.Protocol != res.Runtime.Protocol {
		t.Errorf("round-trip mismatch: %+v", got[0])
	}
}

func closeIfCloser(t *testing.T, ex any) {
	t.Helper()
	closer, ok := ex.(contracts.CapabilityRuntimeCloser)
	if !ok {
		return
	}
	if err := closer.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func mustPinPath(t *testing.T) string {
	t.Helper()
	path, err := runtimepin.LockPath(storeRoot, "example:echo", "1.0.0", pluginTestDigest)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAdapterRetainsGenerationLeaseUntilClose(t *testing.T) {
	adapter, err := NewAdapter(echoResolved(t, "example:echo", capabilityrt.RuntimeKindProcess))
	if err != nil {
		t.Fatalf("NewAdapter: %v", err)
	}
	instance, ok := adapter.(*instanceAdapter)
	if !ok {
		t.Fatalf("adapter type = %T, want *instanceAdapter", adapter)
	}
	if instance.lease == nil || instance.lease.RootDir == "" {
		t.Fatal("adapter did not retain the exact frozen generation lease")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if pin, err := runtimepin.Acquire(ctx, mustPinPath(t), runtimepin.Exclusive); err == nil {
		_ = pin.Close()
		t.Fatal("exclusive generation pin succeeded while adapter lease was held")
	}

	if err := adapter.(contracts.CapabilityRuntimeCloser).Close(); err != nil {
		t.Fatalf("Close adapter: %v", err)
	}
	pin, err := runtimepin.Acquire(context.Background(), mustPinPath(t), runtimepin.Exclusive)
	if err != nil {
		t.Fatalf("exclusive generation pin after adapter close: %v", err)
	}
	if err := pin.Close(); err != nil {
		t.Fatalf("close exclusive generation pin: %v", err)
	}
}

type blockingProviderInstance struct {
	started     chan struct{}
	release     chan struct{}
	closeCalled chan struct{}
	closeErr    error
}

func (b *blockingProviderInstance) Execute(ctx context.Context, req *capabilityrt.Request) (*capabilityrt.Response, error) {
	close(b.started)
	<-b.release
	return &capabilityrt.Response{Result: map[string]any{"done": true}}, nil
}

func (b *blockingProviderInstance) Health(ctx context.Context) error { return nil }

func (b *blockingProviderInstance) Close(ctx context.Context) error {
	close(b.closeCalled)
	return b.closeErr
}

var _ provider.Instance = (*blockingProviderInstance)(nil)

func TestAdapterCloseWaitsForActiveExecutionBeforeReleasingLease(t *testing.T) {
	lease, err := runtimepin.AcquireGeneration(context.Background(), storeRoot, "example:echo", "1.0.0", pluginTestDigest)
	if err != nil {
		t.Fatalf("AcquireGeneration: %v", err)
	}
	instance := &blockingProviderInstance{
		started: make(chan struct{}), release: make(chan struct{}), closeCalled: make(chan struct{}),
	}
	adapter := &instanceAdapter{instance: instance, typ: "example:echo", lease: lease}

	executeDone := make(chan error, 1)
	go func() {
		_, err := adapter.Execute(context.Background(), executionContext(map[string]any{"value": "hold"}))
		executeDone <- err
	}()
	<-instance.started

	closeDone := make(chan error, 1)
	go func() { closeDone <- adapter.Close() }()
	<-instance.closeCalled

	pinPath, err := runtimepin.LockPath(storeRoot, "example:echo", "1.0.0", pluginTestDigest)
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if pin, err := runtimepin.Acquire(waitCtx, pinPath, runtimepin.Exclusive); err == nil {
		_ = pin.Close()
		t.Fatal("exclusive pin succeeded while an adapter execution was still active")
	}

	close(instance.release)
	if err := <-executeDone; err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if err := <-closeDone; err != nil {
		t.Fatalf("Close: %v", err)
	}
	pin, err := runtimepin.Acquire(context.Background(), pinPath, runtimepin.Exclusive)
	if err != nil {
		t.Fatalf("exclusive pin after Close: %v", err)
	}
	if err := pin.Close(); err != nil {
		t.Fatalf("close exclusive pin: %v", err)
	}
}

func TestAdapterRetainsLeaseWhenProviderCloseFails(t *testing.T) {
	lease, err := runtimepin.AcquireGeneration(context.Background(), storeRoot, "example:echo", "1.0.0", pluginTestDigest)
	if err != nil {
		t.Fatalf("AcquireGeneration: %v", err)
	}
	closeErr := errors.New("worker termination unconfirmed")
	instance := &blockingProviderInstance{
		started: make(chan struct{}), release: make(chan struct{}),
		closeCalled: make(chan struct{}), closeErr: closeErr,
	}
	adapter := &instanceAdapter{instance: instance, typ: "example:echo", lease: lease}
	if err := adapter.Close(); !errors.Is(err, closeErr) {
		t.Fatalf("Close error = %v, want %v", err, closeErr)
	}

	pinPath, err := runtimepin.LockPath(storeRoot, "example:echo", "1.0.0", pluginTestDigest)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if pin, err := runtimepin.Acquire(ctx, pinPath, runtimepin.Exclusive); err == nil {
		_ = pin.Close()
		t.Fatal("exclusive pin succeeded after provider close failed")
	}

	// The package quarantine must keep the lock reachable even if the adapter
	// itself is collected; otherwise os.File's finalizer could release it.
	failedCloseLeases.Lock()
	retained := len(failedCloseLeases.leases)
	if retained == 0 || failedCloseLeases.leases[retained-1].typ != "example:echo" || failedCloseLeases.leases[retained-1].err != closeErr {
		failedCloseLeases.Unlock()
		t.Fatal("failed-close lease was not retained by the process quarantine")
	}
	failedCloseLeases.Unlock()
	adapter = nil
	lease = nil
	runtime.GC()

	ctx2, cancel2 := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel2()
	if pin, err := runtimepin.Acquire(ctx2, pinPath, runtimepin.Exclusive); err == nil {
		_ = pin.Close()
		t.Fatal("exclusive pin succeeded after adapter and local lease references became unreachable")
	}

	// Remove the test lease from the process-lifetime quarantine and release it
	// explicitly to avoid contaminating other tests in this process.
	var retainedLease *runtimepin.GenerationLease
	failedCloseLeases.Lock()
	for i := range failedCloseLeases.leases {
		if failedCloseLeases.leases[i].typ == "example:echo" && failedCloseLeases.leases[i].err == closeErr {
			retainedLease = failedCloseLeases.leases[i].lease
			failedCloseLeases.leases = append(failedCloseLeases.leases[:i], failedCloseLeases.leases[i+1:]...)
			break
		}
	}
	failedCloseLeases.Unlock()
	if retainedLease == nil {
		t.Fatal("failed-close lease disappeared from process quarantine")
	}
	if err := retainedLease.Close(); err != nil {
		t.Fatalf("release retained test lease: %v", err)
	}
	pin, err := runtimepin.Acquire(context.Background(), pinPath, runtimepin.Exclusive)
	if err != nil {
		t.Fatalf("exclusive pin after explicit lease release: %v", err)
	}
	_ = pin.Close()
}
