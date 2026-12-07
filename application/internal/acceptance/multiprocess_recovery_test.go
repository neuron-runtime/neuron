package acceptance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/neuron-runtime/neuron/shared/types/apitoken"
	"github.com/neuron-runtime/neuron/shared/types/projectruntime"
	"github.com/neuron-runtime/neuron/shared/types/protocol"
)

const followupCapability = `apiVersion: neuron/v1
kind: Capability

metadata:
  name: followup
  version: 1.0.0

spec:
  capability runtime:
    type: acctest:blocking

  mappings:
    - direction: input
      source: done
      target: done
    - direction: input
      source: sleep_ms
      target: sleep_ms
    - direction: input
      source: marker
      target: marker
    - direction: input
      source: stage
      target: stage
    - direction: output
      source: done
      target: done
    - direction: output
      source: marker
      target: marker
    - direction: output
      source: stage
      target: stage
`

const multiStageBlockingAssembly = `apiVersion: neuron/v1
kind: Assembly

capabilities:
  - ref: blocking
    entry: ../../capabilities/blocking.yaml
  - ref: followup
    entry: ../../capabilities/followup.yaml

bindings:
  - from: blocking
    to: followup
    mappings:
      - target: done
        expression: "source.result.done"
      - target: marker
        expression: "source.result.marker"
      - target: stage
        expression: "'second'"
      - target: sleep_ms
        expression: "0"

result:
  schema:
    - name: done
      type: boolean
    - name: stage
      type: string
  fields:
    - name: done
      source:
        kind: capabilityResult
        capability: followup
        path: [done]
    - name: stage
      source:
        kind: capabilityResult
        capability: followup
        path: [stage]
`

// TestMultiProcessRecoveryHasSingleOwnerAndOrderedReplay starts two project
// runtimes over the same durable store, kills the owner while its first
// capability is running, and starts a replacement while the original read-only
// contender remains alive. It proves the replacement performs one recovery,
// the downstream capability runs only after the recovered upstream stage, and
// the durable result remains retrievable by execution ID.
func TestMultiProcessRecoveryHasSingleOwnerAndOrderedReplay(t *testing.T) {
	t.Setenv("NEURON_EXECUTION_DURABILITY", "durable")

	p := writeProject(t)
	if res := runNeuron(t, p.root, nil, "provider", "build"); res.code != 0 {
		t.Fatalf("provider build exit = %d\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}
	installBlockingRuntime(t, p)
	writeFile(t, filepath.Join(p.root, "capabilities", "blocking.yaml"), blockingCapability)
	writeFile(t, filepath.Join(p.root, "capabilities", "followup.yaml"), followupCapability)
	writeFile(t, filepath.Join(p.root, "assemblies", p.assembly, "assembly.yaml"), multiStageBlockingAssembly)
	buildProject(t, p.root)

	owner := startRuntime(t, p.root)
	if owner.record.ExecutionOwner == nil || !*owner.record.ExecutionOwner {
		t.Fatalf("first runtime execution owner = %v, want true", owner.record.ExecutionOwner)
	}
	contender := startRuntime(t, p.root)
	if contender.record.ExecutionOwner == nil || *contender.record.ExecutionOwner {
		t.Fatalf("second runtime execution owner = %v, want false", contender.record.ExecutionOwner)
	}
	if err := health(contender.record); err != nil {
		t.Fatalf("read-only contender is not serving: %v", err)
	}

	marker := filepath.Join(t.TempDir(), "dispatches.log")
	release := filepath.Join(t.TempDir(), "release-first-stage")
	params, err := json.Marshal(map[string]any{
		"marker":   marker,
		"stage":    "first",
		"sleep_ms": 0,
		"wait_for": release,
	})
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(harness.neuronBin, "--nore-path", harness.noreBin,
		"run", p.assembly, "--params", string(params))
	cmd.Dir = p.root
	cmd.Env = os.Environ()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	runDone := make(chan error, 1)
	go func() { runDone <- cmd.Wait() }()
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})

	waitForMarkerStages(t, marker, []string{"first"}, 30*time.Second)
	inFlight := waitForExecutions(t, owner.record, p.assembly, 10*time.Second, func(items []protocol.ExecutionItem) bool {
		for _, item := range items {
			if item.Status == "running" {
				return true
			}
		}
		return false
	})
	if len(inFlight) != 1 {
		t.Fatalf("in-flight executions = %d, want exactly one: %#v", len(inFlight), inFlight)
	}
	executionID := inFlight[0].ID

	// Kill the owning process group while the first capability is blocked. The
	// run client is expected to lose its HTTP connection; the execution itself
	// remains durable and is recovered by the next owner.
	owner.kill()
	select {
	case err := <-runDone:
		if err == nil {
			t.Fatalf("synchronous run unexpectedly succeeded after owner crash\nstdout: %s", stdout.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("synchronous run did not observe owner crash\nstdout: %s\nstderr: %s", stdout.String(), stderr.String())
	}

	// Keep the original non-owner process alive while a third process takes over.
	// It must remain a frontend and must not independently recover the execution.
	replacement := startRuntime(t, p.root)
	if replacement.record.ExecutionOwner == nil || !*replacement.record.ExecutionOwner {
		t.Fatalf("replacement runtime execution owner = %v, want true", replacement.record.ExecutionOwner)
	}
	if contender.record.ExecutionOwner == nil || *contender.record.ExecutionOwner {
		t.Fatalf("contender execution owner changed unexpectedly: %v", contender.record.ExecutionOwner)
	}

	// The recovered first-stage invocation is also held at the fixture gate.
	// Release it only after its replay marker is observed, so the downstream
	// capability cannot race ahead of the recovery-count assertion.
	waitForMarkerStages(t, marker, []string{"first", "first"}, 30*time.Second)
	if err := os.WriteFile(release, []byte("continue"), 0o600); err != nil {
		t.Fatalf("release recovered first stage: %v", err)
	}

	result := waitForExecutionResult(t, replacement.record, string(executionID), 30*time.Second)
	if result.Status != "completed" {
		t.Fatalf("recovered execution status = %q, want completed (error: %#v)", result.Status, result.Error)
	}
	if result.Error != nil {
		t.Fatalf("recovered execution returned error: %#v", result.Error)
	}
	payload, ok := result.Result.(map[string]any)
	if !ok {
		t.Fatalf("recovered result type = %T, want object", result.Result)
	}
	if payload["done"] != true || payload["stage"] != "second" {
		t.Fatalf("recovered final result = %#v, want done=true and stage=second", payload)
	}

	stages := readMarkerStages(t, marker)
	wantStages := []string{"first", "first", "second"}
	if fmt.Sprint(stages) != fmt.Sprint(wantStages) {
		t.Fatalf("capability dispatch stages = %v, want %v (exactly one replay and one downstream dispatch)", stages, wantStages)
	}

	records, err := projectruntime.ReadAll(p.root)
	if err != nil {
		t.Fatalf("read runtime records: %v", err)
	}
	liveOwners := 0
	for _, record := range records {
		if record.ExecutionOwner == nil || !*record.ExecutionOwner || !runtimeProcessAlive(record.PID) {
			continue
		}
		liveOwners++
	}
	if liveOwners != 1 {
		t.Fatalf("live execution-owner runtime records = %d, want exactly one: %#v", liveOwners, records)
	}
}

func waitForMarkerStages(t *testing.T, path string, want []string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		stages := readMarkerStages(t, path)
		if len(stages) >= len(want) {
			for i := range want {
				if stages[i] != want[i] {
					t.Fatalf("marker stages = %v, first %d want %v", stages, len(want), want)
				}
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("marker stages did not reach %v; got %v", want, stages)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func readMarkerStages(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read dispatch marker: %v", err)
	}
	lines := strings.Fields(string(data))
	return lines
}

func waitForExecutionResult(t *testing.T, record projectruntime.Record, executionID string, timeout time.Duration) protocol.ExecutionResultResponse {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(timeout)
	for {
		// The result API is instance-scoped. Discover the current instance IDs
		// from the authenticated frontend and try the requested execution under
		// each one; only the owning instance can return the result.
		req, err := http.NewRequest(http.MethodGet, record.Endpoint()+protocol.InstancesPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(apitoken.AuthorizationHeader, apitoken.Header(record.Token))
		resp, err := client.Do(req)
		if err != nil {
			if time.Now().After(deadline) {
				t.Fatalf("list instances before result lookup: %v", err)
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		var instancesEnvelope struct {
			Data []protocol.InstanceResponse `json:"data"`
		}
		decodeErr := json.NewDecoder(resp.Body).Decode(&instancesEnvelope)
		status := resp.StatusCode
		resp.Body.Close()
		if decodeErr != nil {
			t.Fatalf("decode instances response: %v", decodeErr)
		}
		if status != http.StatusOK {
			t.Fatalf("list instances status = %d, want 200", status)
		}

		lastStatus := http.StatusNotFound
		for _, instance := range instancesEnvelope.Data {
			resultReq, err := http.NewRequest(
				http.MethodGet,
				record.Endpoint()+protocol.ExecutionResultURL(instance.ID, executionID),
				nil,
			)
			if err != nil {
				t.Fatal(err)
			}
			resultReq.Header.Set(apitoken.AuthorizationHeader, apitoken.Header(record.Token))
			resultResp, err := client.Do(resultReq)
			if err != nil {
				if time.Now().After(deadline) {
					t.Fatalf("get recovered execution result: %v", err)
				}
				continue
			}
			if resultResp.StatusCode == http.StatusOK {
				var envelope struct {
					Data protocol.ExecutionResultResponse `json:"data"`
				}
				decodeErr := json.NewDecoder(resultResp.Body).Decode(&envelope)
				resultResp.Body.Close()
				if decodeErr != nil {
					t.Fatalf("decode execution result: %v", decodeErr)
				}
				return envelope.Data
			}
			lastStatus = resultResp.StatusCode
			resultResp.Body.Close()
			if lastStatus != http.StatusConflict && lastStatus != http.StatusNotFound {
				t.Fatalf("get execution result status = %d, want 200/404/409", lastStatus)
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution %s result did not become available; last status %d", executionID, lastStatus)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func runtimeProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	// A SIGKILLed child may briefly remain as a zombie. Signal(0) still
	// succeeds for zombies, but they cannot serve requests or own execution.
	if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		closeParen := strings.LastIndex(string(data), ")")
		if closeParen >= 0 {
			fields := strings.Fields(string(data)[closeParen+1:])
			return len(fields) > 0 && fields[0] != "Z" && fields[0] != "X"
		}
	}
	return syscall.Kill(pid, 0) == nil
}
