package storage

import (
	"os"
	"testing"
)

func TestOwnerProcessExitedWithoutMachineID(t *testing.T) {
	lease := OwnerLeaseModel{
		ProcessPID:          123,
		ProcessBootID:       "boot-a",
		ProcessPIDNamespace: "pid:[4026532000]",
		ProcessStartTicks:   100,
	}
	current := ownerProcessIdentity{
		BootID:       "boot-a",
		PIDNamespace: "pid:[4026532000]",
	}

	exited := ownerProcessExitedWithIdentity(lease, current, func(pid int) (uint64, error) {
		if pid != lease.ProcessPID {
			t.Fatalf("readStartTicks pid = %d, want %d", pid, lease.ProcessPID)
		}
		return 0, os.ErrNotExist
	})
	if !exited {
		t.Fatal("owner with a missing /proc PID was not recognized as exited when machine-id is unavailable")
	}
}

func TestOwnerProcessExitedRequiresMatchingHostAndPIDNamespace(t *testing.T) {
	lease := OwnerLeaseModel{
		ProcessPID:          123,
		ProcessMachineID:    "machine-a",
		ProcessBootID:       "boot-a",
		ProcessPIDNamespace: "pid:[4026532000]",
		ProcessStartTicks:   100,
	}
	readAlive := func(int) (uint64, error) { return lease.ProcessStartTicks, nil }

	cases := []struct {
		name    string
		current ownerProcessIdentity
	}{
		{
			name: "different machine",
			current: ownerProcessIdentity{
				MachineID: "machine-b", BootID: "boot-a", PIDNamespace: "pid:[4026532000]",
			},
		},
		{
			name: "recorded machine id unavailable",
			current: ownerProcessIdentity{
				BootID: "boot-a", PIDNamespace: "pid:[4026532000]",
			},
		},
		{
			name: "different boot",
			current: ownerProcessIdentity{
				MachineID: "machine-a", BootID: "boot-b", PIDNamespace: "pid:[4026532000]",
			},
		},
		{
			name: "different pid namespace",
			current: ownerProcessIdentity{
				MachineID: "machine-a", BootID: "boot-a", PIDNamespace: "pid:[4026532001]",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if ownerProcessExitedWithIdentity(lease, tc.current, readAlive) {
				t.Fatal("owner was considered exited without matching host and PID namespace identity")
			}
		})
	}
}

func TestOwnerProcessExitedDetectsPIDReuse(t *testing.T) {
	lease := OwnerLeaseModel{
		ProcessPID:          123,
		ProcessBootID:       "boot-a",
		ProcessPIDNamespace: "pid:[4026532000]",
		ProcessStartTicks:   100,
	}
	current := ownerProcessIdentity{BootID: "boot-a", PIDNamespace: "pid:[4026532000]"}
	if !ownerProcessExitedWithIdentity(lease, current, func(int) (uint64, error) {
		return 101, nil
	}) {
		t.Fatal("owner with a reused PID and different process start time was not recognized as exited")
	}
}

func TestOwnerProcessExitedKeepsLeaseOnUnverifiableProcess(t *testing.T) {
	lease := OwnerLeaseModel{
		ProcessPID:          123,
		ProcessBootID:       "boot-a",
		ProcessPIDNamespace: "pid:[4026532000]",
		ProcessStartTicks:   100,
	}
	current := ownerProcessIdentity{BootID: "boot-a", PIDNamespace: "pid:[4026532000]"}
	if ownerProcessExitedWithIdentity(lease, current, func(int) (uint64, error) {
		return 0, os.ErrPermission
	}) {
		t.Fatal("owner lease was reclaimed when process identity could not be verified")
	}
}
