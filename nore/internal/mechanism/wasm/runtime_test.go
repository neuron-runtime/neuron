package wasm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
	"github.com/neuron-runtime/neuron/shared/types/provider"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

const (
	echoSourceDir    = "../../../../examples/capability-runtimes/echo"
	spinSourceDir    = "../../plugin/testdata/spin"
	profileSourceDir = "testdata/profile"
)

var fixtures struct {
	echo    string
	spin    string
	profile string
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
	dir, err := os.MkdirTemp("", "neuron-wasm-fixtures-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	steps := []struct {
		src string
		out string
		env []string
	}{
		{echoSourceDir, filepath.Join(dir, "echo.wasm"), []string{"GOOS=wasip1", "GOARCH=wasm"}},
		{spinSourceDir, filepath.Join(dir, "spin.wasm"), []string{"GOOS=wasip1", "GOARCH=wasm"}},
		{profileSourceDir, filepath.Join(dir, "profile.wasm"), []string{"GOOS=wasip1", "GOARCH=wasm"}},
	}
	for _, s := range steps {
		if err := buildGo(s.src, s.out, s.env); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	fixtures.echo = filepath.Join(dir, "echo.wasm")
	fixtures.spin = filepath.Join(dir, "spin.wasm")
	fixtures.profile = filepath.Join(dir, "profile.wasm")

	code := m.Run()
	if rt, rterr := sharedProcessRuntime(); rterr == nil {
		_ = rt.close(context.Background())
	}
	os.Exit(code)
}

func newSpec(typ, entrypoint string) provider.Spec {
	return provider.Spec{
		Type:       typ,
		Version:    "1.0.0",
		Protocol:   capabilityrt.ProtocolJSONV1,
		Entrypoint: entrypoint,
		RootDir:    filepath.Dir(entrypoint),
	}
}

func TestSharedRuntimeIsProcessGlobal(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	again, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if rt.shared != again.shared {
		t.Fatal("wazero runtime is recreated per Runtime; want one per process")
	}

	cm1, err := rt.shared.compiledModule(context.Background(), fixtures.echo)
	if err != nil {
		t.Fatal(err)
	}
	cm2, err := again.shared.compiledModule(context.Background(), fixtures.echo)
	if err != nil {
		t.Fatal(err)
	}
	if cm1 != cm2 {
		t.Fatal("compiled module is not cached; want one per frozen module")
	}
}

func TestStartRejectsMissingModule(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}

	spec := newSpec("example:echo", filepath.Join(t.TempDir(), "missing.wasm"))
	if _, err := rt.Start(context.Background(), spec); err == nil {
		t.Fatal("expected error for missing wasm module")
	}
}

func TestStartRejectsUnsupportedProtocol(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}

	for _, protocol := range []string{"grpc", "unknown"} {
		t.Run(protocol, func(t *testing.T) {
			spec := newSpec("example:echo", fixtures.echo)
			spec.Protocol = protocol
			if _, err := rt.Start(context.Background(), spec); err == nil {
				t.Fatalf("expected unsupported protocol %q to be rejected", protocol)
			}
		})
	}
}

func TestRoundTrip(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}

	inst, err := rt.Start(context.Background(), newSpec("example:echo", fixtures.echo))
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close(context.Background())

	resp, err := inst.Execute(context.Background(), &capabilityrt.Request{
		Params: map[string]any{"value": "hello"},
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if resp.Result["value"] != "hello" {
		t.Errorf("value = %v, want hello", resp.Result["value"])
	}
	if resp.Result["type"] != "example:echo" {
		t.Errorf("type = %v, want example:echo", resp.Result["type"])
	}
}

func TestTimesOut(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}

	spec := newSpec("example:spin", fixtures.spin)
	inst, err := rt.Start(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close(context.Background())

	// Cold start is deliberately outside the execution deadline: compiling and
	// instantiating a module is once-per-module setup shared by every instance,
	// and a large module can take seconds to compile. It is bounded separately
	// by compileTimeout, so warm the module here and assert that bound rather
	// than folding compile latency into the execution-timeout assertion below.
	start := time.Now()
	if _, err := inst.(*instance).compiledModule(context.Background()); err != nil {
		t.Fatalf("compile module: %v", err)
	}
	if elapsed := time.Since(start); elapsed > compileTimeout {
		t.Errorf("cold start took %v, exceeding compileTimeout %v", elapsed, compileTimeout)
	}

	inst.(*instance).SetTimeout(300 * time.Millisecond)

	start = time.Now()
	_, err = inst.Execute(context.Background(), &capabilityrt.Request{Params: map[string]any{"value": "x"}})
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !bytes.Contains([]byte(err.Error()), []byte("timed out")) {
		t.Errorf("error = %q, want timed out", err)
	}
	// A 300ms budget must interrupt a runaway module promptly, not merely
	// eventually.
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("timeout took too long: %v", elapsed)
	}
}

// TestCallerDeadlineShortensExecution verifies that a caller can always tighten
// the execution budget: the effective timeout is the smaller of the instance
// configuration and whatever remains on the caller's own deadline.
func TestCallerDeadlineShortensExecution(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	// Deliberately no rt.Close: the Backend wraps the process-global wazero
	// runtime, so closing it would tear down WASM support for every later test
	// in this binary. TestMain closes the shared runtime exactly once at exit.

	inst, err := rt.Start(context.Background(), newSpec("example:spin", fixtures.spin))
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close(context.Background())

	if _, err := inst.(*instance).compiledModule(context.Background()); err != nil {
		t.Fatalf("compile module: %v", err)
	}

	// Instance budget is deliberately longer than the caller's deadline.
	inst.(*instance).SetTimeout(10 * time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	if _, err := inst.Execute(ctx, &capabilityrt.Request{Params: map[string]any{"value": "x"}}); err == nil {
		t.Fatal("expected the caller's deadline to end the execution")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("caller deadline took too long to apply: %v", elapsed)
	}
}

func TestReusesRuntimeAcrossExecutions(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}

	inst, err := rt.Start(context.Background(), newSpec("example:echo", fixtures.echo))
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close(context.Background())

	for i := 0; i < 3; i++ {
		resp, err := inst.Execute(context.Background(), &capabilityrt.Request{Params: map[string]any{"value": "hi"}})
		if err != nil {
			t.Fatalf("Execute #%d: %v", i, err)
		}
		if resp.Result["value"] != "hi" {
			t.Errorf("Execute #%d: value = %v, want hi", i, resp.Result["value"])
		}
	}
}

// TestConcurrentHealthAndExecuteOnSameInstance exercises the cold-start path
// through both public instance methods at once. The entrypoint is copied to a
// unique path so no earlier test can warm the process-wide compiled-module cache.
func TestConcurrentHealthAndExecuteOnSameInstance(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}

	module, err := os.ReadFile(fixtures.echo)
	if err != nil {
		t.Fatalf("read echo fixture: %v", err)
	}
	entrypoint := filepath.Join(t.TempDir(), "echo.wasm")
	if err := os.WriteFile(entrypoint, module, 0o600); err != nil {
		t.Fatalf("write isolated echo fixture: %v", err)
	}

	inst, err := rt.Start(context.Background(), newSpec("example:echo", entrypoint))
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close(context.Background())

	const callers = 2 // one Health and one Execute call race through cold compilation
	start := make(chan struct{})
	errs := make(chan error, callers)
	var wg sync.WaitGroup

	for n := 0; n < callers; n++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			<-start

			if n%2 == 0 {
				if err := inst.Health(context.Background()); err != nil {
					errs <- fmt.Errorf("Health #%d: %w", n, err)
				}
				return
			}

			value := fmt.Sprintf("concurrent-%d", n)
			resp, err := inst.Execute(context.Background(), &capabilityrt.Request{
				Params: map[string]any{"value": value},
			})
			if err != nil {
				errs <- fmt.Errorf("Execute #%d: %w", n, err)
				return
			}
			if got := resp.Result["value"]; got != value {
				errs <- fmt.Errorf("Execute #%d value = %v, want %q", n, got, value)
			}
		}(n)
	}

	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// compileGateRuntime pauses the first cold compilation so cancellation and
// shutdown can be exercised deterministically without relying on module size
// or compiler timing.
type compileGateRuntime struct {
	wazero.Runtime
	calls        atomic.Int32
	firstStarted chan struct{}
}

func (r *compileGateRuntime) CompileModule(ctx context.Context, binary []byte) (wazero.CompiledModule, error) {
	if r.calls.Add(1) == 1 {
		close(r.firstStarted)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return r.Runtime.CompileModule(ctx, binary)
}

// TestCanceledCompileLeaderDoesNotStrandWaitersDuringShutdown verifies that
// an already-admitted waiter can take over a canceled cold compile while
// provider shutdown has closed admission, and that shutdown drains both calls
// before closing the Wazero runtime.
func TestCanceledCompileLeaderDoesNotStrandWaitersDuringShutdown(t *testing.T) {
	base := wazero.NewRuntimeWithConfig(
		context.Background(),
		wazero.NewRuntimeConfig().WithCloseOnContextDone(true),
	)
	if _, err := wasi_snapshot_preview1.Instantiate(context.Background(), base); err != nil {
		_ = base.Close(context.Background())
		t.Fatalf("instantiate WASI host: %v", err)
	}
	defer base.Close(context.Background())

	gated := &compileGateRuntime{Runtime: base, firstStarted: make(chan struct{})}
	shared := &wasmRuntime{rt: gated, compiled: make(map[string]wazero.CompiledModule)}

	module, err := os.ReadFile(fixtures.echo)
	if err != nil {
		t.Fatalf("read echo fixture: %v", err)
	}
	entrypoint := filepath.Join(t.TempDir(), "compile-waiter.wasm")
	if err := os.WriteFile(entrypoint, module, 0o600); err != nil {
		t.Fatalf("write isolated echo fixture: %v", err)
	}

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	defer cancelLeader()
	leaderResult := make(chan error, 1)
	go func() {
		if err := shared.beginOperation(); err != nil {
			leaderResult <- err
			return
		}
		defer shared.endOperation()
		_, err := shared.compiledModule(leaderCtx, entrypoint)
		leaderResult <- err
	}()

	select {
	case <-gated.firstStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("compile leader did not enter the gated compiler")
	}

	waiterResult := make(chan error, 1)
	go func() {
		if err := shared.beginOperation(); err != nil {
			waiterResult <- err
			return
		}
		defer shared.endOperation()
		_, err := shared.compiledModule(context.Background(), entrypoint)
		waiterResult <- err
	}()
	// Let the second operation join the in-flight compilation before shutdown
	// and leader cancellation are introduced.
	time.Sleep(25 * time.Millisecond)

	closeResult := make(chan error, 1)
	go func() { closeResult <- shared.close(context.Background()) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		shared.mu.RLock()
		closing := shared.closing
		shared.mu.RUnlock()
		if closing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("shutdown did not close runtime admission")
		}
		time.Sleep(time.Millisecond)
	}

	if err := shared.beginOperation(); err == nil {
		shared.endOperation()
		t.Fatal("runtime admitted new work after shutdown began")
	}
	cancelLeader()

	select {
	case err := <-leaderResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("compile leader error = %v, want context cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled compile leader did not return")
	}
	select {
	case err := <-waiterResult:
		if err != nil {
			t.Fatalf("compile waiter failed to take over: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("compile waiter was stranded after leader cancellation")
	}
	select {
	case err := <-closeResult:
		if err != nil {
			t.Fatalf("shutdown after compilation drain: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not finish after compile leader and waiter drained")
	}

	if calls := gated.calls.Load(); calls != 2 {
		t.Fatalf("CompileModule calls = %d, want leader attempt plus waiter takeover", calls)
	}
	shared.mu.RLock()
	closed := shared.closed
	cached := len(shared.compiled)
	shared.mu.RUnlock()
	if !closed || cached != 0 {
		t.Fatalf("runtime closed = %v, cached modules = %d; want closed with empty cache", closed, cached)
	}
}

// TestConcurrentExecutions proves executions do not serialize: many adapters
// (instances) hot-sharing one runtime and one compiled module must serve
// concurrent executions from their own sandboxed modules.
func TestConcurrentExecutions(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}

	instances := make([]provider.Instance, 4)
	for i := range instances {
		inst, err := rt.Start(context.Background(), newSpec("example:echo", fixtures.echo))
		if err != nil {
			t.Fatal(err)
		}
		instances[i] = inst
		defer inst.Close(context.Background())
	}

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(inst provider.Instance, g int) {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				resp, err := inst.Execute(context.Background(), &capabilityrt.Request{Params: map[string]any{"value": "hi"}})
				if err != nil {
					t.Errorf("goroutine %d Execute #%d: %v", g, i, err)
					return
				}
				if resp.Result["value"] != "hi" {
					t.Errorf("goroutine %d Execute #%d: value = %v, want hi", g, i, resp.Result["value"])
				}
			}
		}(instances[g], g)
	}
	wg.Wait()
}

// TestRuntimeSurvivesInstanceClose verifies Close is a no-op: the shared
// runtime keeps serving other instances after one is closed.
func TestRuntimeSurvivesInstanceClose(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}

	inst, err := rt.Start(context.Background(), newSpec("example:echo", fixtures.echo))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inst.Execute(context.Background(), &capabilityrt.Request{Params: map[string]any{"value": "hi"}}); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if err := inst.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	again, err := rt.Start(context.Background(), newSpec("example:echo", fixtures.echo))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close(context.Background())
	resp, err := again.Execute(context.Background(), &capabilityrt.Request{Params: map[string]any{"value": "hi"}})
	if err != nil {
		t.Fatalf("Execute after Close: %v", err)
	}
	if resp.Result["value"] != "hi" {
		t.Errorf("value = %v, want hi", resp.Result["value"])
	}
}

func TestOutputCaptureBoundsRetainedBytesAndDrainsWrites(t *testing.T) {
	capture := newOutputCapture(5)
	written, err := capture.Write([]byte("123"))
	if err != nil || written != 3 {
		t.Fatalf("first Write = (%d, %v), want (3, nil)", written, err)
	}
	written, err = capture.Write([]byte("456789"))
	if err != nil || written != 6 {
		t.Fatalf("overflow Write = (%d, %v), want (6, nil)", written, err)
	}
	if got := capture.String(); got != "12345" {
		t.Fatalf("retained output = %q, want %q", got, "12345")
	}
	if !capture.overflow {
		t.Fatal("capture did not record overflow")
	}
}

func TestOutputCaptureEnforcesSharedCombinedBudget(t *testing.T) {
	budget := &outputBudget{limit: 6}
	stdout := newOutputCapture(10, budget)
	stderr := newOutputCapture(10, budget)

	if written, err := stdout.Write([]byte("1234")); err != nil || written != 4 {
		t.Fatalf("stdout Write = (%d, %v), want (4, nil)", written, err)
	}
	if written, err := stderr.Write([]byte("5678")); err != nil || written != 4 {
		t.Fatalf("stderr Write = (%d, %v), want (4, nil)", written, err)
	}
	if got := stdout.Len() + stderr.Len(); got != 6 {
		t.Fatalf("combined retained bytes = %d, want exactly 6", got)
	}
	if stdout.overflow || stderr.overflow {
		t.Fatal("per-stream limits unexpectedly overflowed")
	}
	if !budget.overflow {
		t.Fatal("aggregate budget did not record overflow")
	}
}

func TestOutputCaptureSnapshotsAreSafeDuringConcurrentWrites(t *testing.T) {
	capture := newOutputCapture(1 << 20)
	payload := bytes.Repeat([]byte("x"), 128)
	const writers = 4
	const writesPerWorker = 200
	var wg sync.WaitGroup
	for n := 0; n < writers; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for write := 0; write < writesPerWorker; write++ {
				if _, err := capture.Write(payload); err != nil {
					t.Errorf("write output: %v", err)
					return
				}
			}
		}()
	}
	finished := make(chan struct{})
	snapshotsDone := make(chan struct{})
	go func() {
		defer close(snapshotsDone)
		for {
			_ = capture.Len()
			_ = capture.String()
			_ = capture.Bytes()
			_ = capture.Overflow()
			select {
			case <-finished:
				return
			default:
			}
		}
	}()
	wg.Wait()
	close(finished)
	<-snapshotsDone
	if got, want := capture.Len(), writers*writesPerWorker*len(payload); got != want {
		t.Fatalf("captured bytes = %d, want %d", got, want)
	}
	if capture.Overflow() {
		t.Fatal("capture unexpectedly overflowed")
	}
	snapshot := capture.Bytes()
	snapshot[0] = 'z'
	if got := capture.String()[0]; got != 'x' {
		t.Fatalf("mutating a byte snapshot changed retained output: first byte = %q", got)
	}
}

func TestOutputCaptureSharedBudgetIsSafeForConcurrentStreams(t *testing.T) {
	budget := &outputBudget{limit: 1024}
	stdout := newOutputCapture(0, budget)
	stderr := newOutputCapture(0, budget)
	payload := bytes.Repeat([]byte("x"), 2048)
	var wg sync.WaitGroup
	const writersPerStream = 4
	wg.Add(writersPerStream * 2)
	for n := 0; n < writersPerStream; n++ {
		go func() {
			defer wg.Done()
			_, _ = stdout.Write(payload)
		}()
		go func() {
			defer wg.Done()
			_, _ = stderr.Write(payload)
		}()
	}
	wg.Wait()

	if got := stdout.Len() + stderr.Len(); got != 1024 {
		t.Fatalf("combined retained bytes = %d, want 1024", got)
	}
	if !budget.overflow {
		t.Fatal("aggregate budget did not record concurrent overflow")
	}
}

func TestOutputCaptureZeroLimitPreservesLegacyUnboundedBehavior(t *testing.T) {
	capture := newOutputCapture(0)
	if _, err := capture.Write([]byte("unbounded")); err != nil {
		t.Fatal(err)
	}
	if got := capture.String(); got != "unbounded" {
		t.Fatalf("output = %q", got)
	}
	if capture.overflow {
		t.Fatal("unbounded capture unexpectedly overflowed")
	}
}

func TestParseOutputLimits(t *testing.T) {
	tests := []struct {
		name    string
		config  map[string]any
		want    outputLimits
		wantErr bool
	}{
		{name: "omitted", want: outputLimits{}},
		{name: "all streams", config: map[string]any{"output_limits": map[string]any{"stdout_bytes": 128, "stderr_bytes": int64(64), "combined_bytes": 160}}, want: outputLimits{stdoutBytes: 128, stderrBytes: 64, combinedBytes: 160}},
		{name: "float integral", config: map[string]any{"output_limits": map[string]any{"stdout_bytes": float64(32)}}, want: outputLimits{stdoutBytes: 32}},
		{name: "non integral", config: map[string]any{"output_limits": map[string]any{"stdout_bytes": 1.5}}, wantErr: true},
		{name: "float overflow", config: map[string]any{"output_limits": map[string]any{"stdout_bytes": float64(9223372036854775808)}}, wantErr: true},
		{name: "zero", config: map[string]any{"output_limits": map[string]any{"stdout_bytes": 0}}, wantErr: true},
		{name: "unknown key", config: map[string]any{"output_limits": map[string]any{"combined_limit": 10}}, wantErr: true},
		{name: "wrong object type", config: map[string]any{"output_limits": "10"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseOutputLimits(tt.config)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseOutputLimits error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("limits = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseRequestLimit(t *testing.T) {
	tests := []struct {
		name    string
		config  map[string]any
		want    int64
		wantErr bool
	}{
		{name: "omitted"},
		{name: "positive integer", config: map[string]any{"request_limits": map[string]any{"max_bytes": 128}}, want: 128},
		{name: "integral float", config: map[string]any{"request_limits": map[string]any{"max_bytes": float64(64)}}, want: 64},
		{name: "zero", config: map[string]any{"request_limits": map[string]any{"max_bytes": 0}}, wantErr: true},
		{name: "fractional", config: map[string]any{"request_limits": map[string]any{"max_bytes": 1.5}}, wantErr: true},
		{name: "overflow", config: map[string]any{"request_limits": map[string]any{"max_bytes": float64(9223372036854775808)}}, wantErr: true},
		{name: "unknown key", config: map[string]any{"request_limits": map[string]any{"bytes": 10}}, wantErr: true},
		{name: "wrong object type", config: map[string]any{"request_limits": 10}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseRequestLimit(tt.config)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseRequestLimit error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("limit = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestParseModuleLimit(t *testing.T) {
	tests := []struct {
		name    string
		config  map[string]any
		want    int64
		wantErr bool
	}{
		{name: "omitted"},
		{name: "positive", config: map[string]any{"module_limits": map[string]any{"max_bytes": 1024}}, want: 1024},
		{name: "integral float", config: map[string]any{"module_limits": map[string]any{"max_bytes": float64(64)}}, want: 64},
		{name: "zero", config: map[string]any{"module_limits": map[string]any{"max_bytes": 0}}, wantErr: true},
		{name: "fractional", config: map[string]any{"module_limits": map[string]any{"max_bytes": 1.5}}, wantErr: true},
		{name: "unknown key", config: map[string]any{"module_limits": map[string]any{"bytes": 10}}, wantErr: true},
		{name: "wrong object type", config: map[string]any{"module_limits": 10}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseModuleLimit(tt.config)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseModuleLimit error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("limit = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestWASIExecutionRejectsOversizedModuleBeforeCompilation(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	module, err := os.ReadFile(fixtures.echo)
	if err != nil {
		t.Fatalf("read echo fixture: %v", err)
	}
	entrypoint := filepath.Join(t.TempDir(), "module-limit.wasm")
	if err := os.WriteFile(entrypoint, module, 0o600); err != nil {
		t.Fatalf("write isolated echo fixture: %v", err)
	}
	spec := newSpec("example:echo", entrypoint)
	spec.Config = map[string]any{"module_limits": map[string]any{"max_bytes": 1}}
	inst, err := rt.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer inst.Close(context.Background())

	_, err = inst.Execute(context.Background(), &capabilityrt.Request{Params: map[string]any{"value": "small request"}})
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("configured module limit is 1 bytes")) {
		t.Fatalf("Execute error = %v, want module size rejection", err)
	}
	if rt.shared.hasCompiled(entrypoint) {
		t.Fatal("oversized module was compiled")
	}
}

func TestWASIHealthRejectsOversizedCachedModule(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	module, err := os.ReadFile(fixtures.echo)
	if err != nil {
		t.Fatalf("read echo fixture: %v", err)
	}
	entrypoint := filepath.Join(t.TempDir(), "cached-module-limit.wasm")
	if err := os.WriteFile(entrypoint, module, 0o600); err != nil {
		t.Fatalf("write isolated echo fixture: %v", err)
	}

	// First instance compiles the artifact without a size ceiling.
	first, err := rt.Start(context.Background(), newSpec("example:echo", entrypoint))
	if err != nil {
		t.Fatalf("Start first instance: %v", err)
	}
	if err := first.Health(context.Background()); err != nil {
		t.Fatalf("initial Health: %v", err)
	}
	_ = first.Close(context.Background())

	// A second instance must apply its own host limit even on a warm cache hit.
	spec := newSpec("example:echo", entrypoint)
	spec.Config = map[string]any{"module_limits": map[string]any{"max_bytes": 1}}
	second, err := rt.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start limited instance: %v", err)
	}
	defer second.Close(context.Background())
	if err := second.Health(context.Background()); err == nil || !bytes.Contains([]byte(err.Error()), []byte("configured module limit is 1 bytes")) {
		t.Fatalf("Health error = %v, want cached module size rejection", err)
	}
}

func TestStartRejectsInvalidModuleLimitConfiguration(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	spec := newSpec("example:echo", fixtures.echo)
	spec.Config = map[string]any{"module_limits": map[string]any{"max_bytes": 0}}
	if _, err := rt.Start(context.Background(), spec); err == nil {
		t.Fatal("Start accepted zero module limit")
	}
}

func TestWASIExecutionRejectsOversizedRequestBeforeCompilation(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	module, err := os.ReadFile(fixtures.echo)
	if err != nil {
		t.Fatalf("read echo fixture: %v", err)
	}
	entrypoint := filepath.Join(t.TempDir(), "request-limit.wasm")
	if err := os.WriteFile(entrypoint, module, 0o600); err != nil {
		t.Fatalf("write isolated echo fixture: %v", err)
	}
	spec := newSpec("example:echo", entrypoint)
	spec.Config = map[string]any{"request_limits": map[string]any{"max_bytes": 8}}
	inst, err := rt.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer inst.Close(context.Background())

	_, err = inst.Execute(context.Background(), &capabilityrt.Request{Params: map[string]any{"value": "larger than eight bytes"}})
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("configured limit is 8 bytes")) {
		t.Fatalf("Execute error = %v, want serialized request limit rejection", err)
	}
	if rt.shared.hasCompiled(entrypoint) {
		t.Fatal("oversized request triggered module compilation before rejection")
	}
}

func TestStartRejectsInvalidRequestLimitConfiguration(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	spec := newSpec("example:echo", fixtures.echo)
	spec.Config = map[string]any{"request_limits": map[string]any{"max_bytes": 0}}
	if _, err := rt.Start(context.Background(), spec); err == nil {
		t.Fatal("Start accepted zero request limit")
	}
}

func TestWASIExecutionRejectsStdoutCaptureOverflow(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	spec := newSpec("example:echo", fixtures.echo)
	spec.Config = map[string]any{"output_limits": map[string]any{"stdout_bytes": 8}}
	inst, err := rt.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer inst.Close(context.Background())
	_, err = inst.Execute(context.Background(), &capabilityrt.Request{Params: map[string]any{"value": "output exceeds eight bytes"}})
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("stdout exceeded configured capture limit of 8 bytes")) {
		t.Fatalf("Execute error = %v, want stdout capture overflow", err)
	}
}

func TestWASIExecutionRejectsCombinedOutputOverflow(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	spec := newSpec("example:echo", fixtures.echo)
	spec.Config = map[string]any{"output_limits": map[string]any{
		"stdout_bytes":   1024,
		"stderr_bytes":   1024,
		"combined_bytes": 8,
	}}
	inst, err := rt.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer inst.Close(context.Background())

	_, err = inst.Execute(context.Background(), &capabilityrt.Request{
		Params: map[string]any{"value": "output exceeds aggregate budget"},
	})
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("combined stdout and stderr exceeded configured capture limit of 8 bytes")) {
		t.Fatalf("Execute error = %v, want aggregate output overflow", err)
	}
}

func TestStartRejectsInvalidOutputLimitConfiguration(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	spec := newSpec("example:echo", fixtures.echo)
	spec.Config = map[string]any{"output_limits": map[string]any{"stdout_bytes": 0}}
	if _, err := rt.Start(context.Background(), spec); err == nil {
		t.Fatal("Start accepted zero output capture limit")
	}
}

func TestStartRejectsInvalidExecutionLimitConfiguration(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	spec := newSpec("example:echo", fixtures.echo)
	spec.Config = map[string]any{"execution_limits": map[string]any{"max_concurrent": 0}}
	if _, err := rt.Start(context.Background(), spec); err == nil {
		t.Fatal("Start accepted zero max_concurrent")
	}
}

func TestStartRejectsWaiterLimitWithoutConcurrentLimit(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	spec := newSpec("example:echo", fixtures.echo)
	spec.Config = map[string]any{"execution_limits": map[string]any{"max_waiters": 2}}
	if _, err := rt.Start(context.Background(), spec); err == nil {
		t.Fatal("Start accepted max_waiters without max_concurrent")
	}
}

func TestConfiguredExecutionTimeoutBoundsGuestExecution(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	spec := newSpec("example:spin", fixtures.spin)
	spec.Config = map[string]any{"execution_limits": map[string]any{"timeout_ms": 300}}
	inst, err := rt.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer inst.Close(context.Background())

	if _, err := inst.(*instance).compiledModule(context.Background()); err != nil {
		t.Fatalf("compile module: %v", err)
	}
	start := time.Now()
	_, err = inst.Execute(context.Background(), &capabilityrt.Request{Params: map[string]any{"value": "x"}})
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("timed out after 300ms")) {
		t.Fatalf("Execute error = %v, want configured 300ms timeout", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("configured timeout took too long to interrupt guest: %v", elapsed)
	}
}

func TestStartRejectsInvalidExecutionTimeoutConfiguration(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	spec := newSpec("example:echo", fixtures.echo)
	spec.Config = map[string]any{"execution_limits": map[string]any{"timeout_ms": 0}}
	if _, err := rt.Start(context.Background(), spec); err == nil {
		t.Fatal("Start accepted zero execution timeout")
	}
}

func TestCallerDeadlineTakesPrecedenceOverConfiguredExecutionTimeout(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	spec := newSpec("example:spin", fixtures.spin)
	spec.Config = map[string]any{"execution_limits": map[string]any{"timeout_ms": 5000}}
	inst, err := rt.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer inst.Close(context.Background())

	if _, err := inst.(*instance).compiledModule(context.Background()); err != nil {
		t.Fatalf("compile module: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err = inst.Execute(ctx, &capabilityrt.Request{Params: map[string]any{"value": "x"}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Execute error = %v, want caller context deadline", err)
	}
	if strings.Contains(err.Error(), "timed out after") {
		t.Fatalf("Execute error = %v, want caller deadline rather than configured timeout", err)
	}
}

func TestWASIInstanceCloseRejectsFurtherOperations(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	inst, err := rt.Start(context.Background(), newSpec("example:echo", fixtures.echo))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := inst.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := inst.Execute(context.Background(), &capabilityrt.Request{}); !errors.Is(err, errExecutionAdmissionClosed) {
		t.Fatalf("Execute after Close = %v, want closed-instance error", err)
	}
	if err := inst.Health(context.Background()); !errors.Is(err, errExecutionAdmissionClosed) {
		t.Fatalf("Health after Close = %v, want closed-instance error", err)
	}
	if err := inst.Close(context.Background()); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
}

func TestWASIInstanceCloseWaitsForRunningGuestAndCanBeRetried(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}
	spec := newSpec("example:spin", fixtures.spin)
	spec.Config = map[string]any{"execution_limits": map[string]any{"timeout_ms": 10000}}
	inst, err := rt.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := inst.(*instance).compiledModule(context.Background()); err != nil {
		t.Fatalf("compile module: %v", err)
	}

	executionCtx, cancelExecution := context.WithCancel(context.Background())
	executionResult := make(chan error, 1)
	go func() {
		_, executeErr := inst.Execute(executionCtx, &capabilityrt.Request{Params: map[string]any{"value": "x"}})
		executionResult <- executeErr
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		rt.shared.mu.RLock()
		active := rt.shared.active
		rt.shared.mu.RUnlock()
		if active > 0 {
			break
		}
		if time.Now().After(deadline) {
			cancelExecution()
			t.Fatal("Execute did not enter the shared runtime")
		}
		time.Sleep(time.Millisecond)
	}

	closeCtx, cancelClose := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelClose()
	if err := inst.Close(closeCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close while guest is running = %v, want context deadline", err)
	}
	if _, err := inst.Execute(context.Background(), &capabilityrt.Request{}); !errors.Is(err, errExecutionAdmissionClosed) {
		t.Fatalf("Execute after timed-out Close = %v, want closed-instance error", err)
	}

	cancelExecution()
	select {
	case <-executionResult:
	case <-time.After(5 * time.Second):
		t.Fatal("guest did not stop after caller cancellation")
	}
	if err := inst.Close(context.Background()); err != nil {
		t.Fatalf("retry Close after guest stopped: %v", err)
	}
}

func TestProviderCloseWaiterHonorsItsOwnContext(t *testing.T) {
	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}

	// Model another caller currently owning the shutdown attempt. The waiter
	// must be able to abandon its wait without acquiring ownership or closing
	// the process-global runtime itself.
	rt.shared.closeMu.Lock()
	rt.shared.closeRunning = true
	rt.shared.closeDone = make(chan struct{})
	rt.shared.closeMu.Unlock()
	t.Cleanup(func() {
		rt.shared.closeMu.Lock()
		rt.shared.closeRunning = false
		rt.shared.closeDone = nil
		rt.shared.closeMu.Unlock()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = rt.Close(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("concurrent Close = %v, want caller deadline", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("concurrent Close ignored its context for %v", elapsed)
	}
}

func TestProviderCloseDrainsGuestAndRejectsNewInstances(t *testing.T) {
	wazeroRuntime := wazero.NewRuntimeWithConfig(
		context.Background(),
		wazero.NewRuntimeConfig().WithCloseOnContextDone(true),
	)
	if _, err := wasi_snapshot_preview1.Instantiate(context.Background(), wazeroRuntime); err != nil {
		_ = wazeroRuntime.Close(context.Background())
		t.Fatalf("instantiate WASI host: %v", err)
	}
	shared := &wasmRuntime{rt: wazeroRuntime, compiled: make(map[string]wazero.CompiledModule)}
	provider := &Provider{shared: shared}
	t.Cleanup(func() {
		if err := provider.Close(context.Background()); err != nil {
			t.Errorf("cleanup provider runtime: %v", err)
		}
	})

	spec := newSpec("example:spin", fixtures.spin)
	spec.Config = map[string]any{"execution_limits": map[string]any{"timeout_ms": 10000}}
	inst, err := provider.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := inst.(*instance).compiledModule(context.Background()); err != nil {
		t.Fatalf("compile module: %v", err)
	}

	executionCtx, cancelExecution := context.WithCancel(context.Background())
	defer cancelExecution()
	executionResult := make(chan error, 1)
	go func() {
		_, executeErr := inst.Execute(executionCtx, &capabilityrt.Request{Params: map[string]any{"value": "x"}})
		executionResult <- executeErr
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		shared.mu.RLock()
		active := shared.active
		shared.mu.RUnlock()
		if active > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Execute did not enter the provider runtime")
		}
		time.Sleep(time.Millisecond)
	}

	ownerCtx, cancelOwner := context.WithTimeout(context.Background(), 100*time.Millisecond)
	ownerResult := make(chan error, 1)
	go func() {
		ownerResult <- provider.Close(ownerCtx)
	}()

	deadline = time.Now().Add(5 * time.Second)
	for {
		shared.mu.RLock()
		closing := shared.closing
		shared.mu.RUnlock()
		if closing {
			break
		}
		if time.Now().After(deadline) {
			cancelOwner()
			t.Fatal("provider shutdown did not close operation admission")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := provider.Start(context.Background(), newSpec("example:echo", fixtures.echo)); err == nil {
		t.Fatal("Start admitted a new instance after provider shutdown began")
	}

	waiterCtx, cancelWaiter := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelWaiter()
	waiterResult := make(chan error, 1)
	go func() {
		waiterResult <- provider.Close(waiterCtx)
	}()

	select {
	case err := <-ownerResult:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("shutdown owner Close = %v, want caller deadline", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown owner did not honor its own deadline")
	}
	cancelOwner()

	// The second caller must survive the first attempt's timeout and become
	// the next shutdown owner. It remains blocked until the active guest exits.
	select {
	case err := <-waiterResult:
		t.Fatalf("waiting Close returned before guest drained: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	cancelExecution()
	select {
	case <-executionResult:
	case <-time.After(5 * time.Second):
		t.Fatal("guest did not stop after caller cancellation")
	}
	select {
	case err := <-waiterResult:
		if err != nil {
			t.Fatalf("waiting Close after guest drained: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiting Close did not take over and finish shutdown")
	}
	if err := provider.Close(context.Background()); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
}
