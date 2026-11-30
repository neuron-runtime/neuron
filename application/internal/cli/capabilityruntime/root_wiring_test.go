package capabilityruntime_test

import (
	"testing"

	"github.com/neuron-runtime/neuron/application/internal/cli"
)

func TestRootRegistersCanonicalGroupAndDeprecatedAlias(t *testing.T) {
	cases := []struct {
		args    []string
		name    string
		wantRes []string
	}{
		{[]string{"capability-runtime", "list"}, "list", nil},
		{[]string{"capability-runtime", "inspect", "example:echo@1.2.0"}, "inspect", []string{"example:echo@1.2.0"}},
		{[]string{"capability-runtime", "build"}, "build", nil},
		{[]string{"capability-runtime", "pack", "example:echo@1.2.0"}, "pack", []string{"example:echo@1.2.0"}},
		{[]string{"capability-runtime", "verify", "package.tar.gz"}, "verify", []string{"package.tar.gz"}},
		{[]string{"capability", "runtime", "list"}, "list", nil},
		{[]string{"capability", "runtime", "verify", "package.tar.gz"}, "verify", []string{"package.tar.gz"}},
	}
	for _, tc := range cases {
		cmd, rest, err := cli.RootCmd.Find(tc.args)
		if err != nil {
			t.Fatalf("Find(%v): %v", tc.args, err)
		}
		if cmd.Name() != tc.name {
			t.Errorf("Find(%v) resolved %q, want %q", tc.args, cmd.Name(), tc.name)
		}
		if len(rest) != len(tc.wantRes) {
			t.Errorf("Find(%v) left %v unresolved, want %v", tc.args, rest, tc.wantRes)
			continue
		}
		for i, want := range tc.wantRes {
			if rest[i] != want {
				t.Errorf("Find(%v) left %v unresolved, want %v", tc.args, rest, tc.wantRes)
				break
			}
		}
	}
}
