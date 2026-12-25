package executor

import (
	"runtime"
	"testing"

	executorrt "github.com/xiron-runtime/xiron/shared/types/executor"
)

func TestPlatformForRuntime(t *testing.T) {
	cases := []struct {
		runtimeType string
		want        string
	}{
		{executorrt.RuntimeKindWasm, executorrt.PlatformWasm},
		{executorrt.RuntimeKindProcess, HostPlatform()},
		{"", HostPlatform()},
		{executorrt.RuntimeKindContainer, HostPlatform()},
		{executorrt.RuntimeKindRemote, HostPlatform()},
	}
	for _, tc := range cases {
		if got := PlatformForRuntime(tc.runtimeType); got != tc.want {
			t.Errorf("PlatformForRuntime(%q) = %q, want %q", tc.runtimeType, got, tc.want)
		}
	}
	if HostPlatform() == executorrt.PlatformWasm {
		t.Error("HostPlatform must not collide with the wasm platform key")
	}
}

func TestHostPlatformShape(t *testing.T) {
	got := HostPlatform()
	if got != runtime.GOOS+"-"+runtime.GOARCH {
		t.Errorf("HostPlatform() = %q, want %q", got, runtime.GOOS+"-"+runtime.GOARCH)
	}
}
