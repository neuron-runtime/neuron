package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type ownerProcessIdentity struct {
	PID          int
	MachineID    string
	BootID       string
	PIDNamespace string
	StartTicks   uint64
}

func currentOwnerProcessIdentity() ownerProcessIdentity {
	identity := ownerProcessIdentity{PID: os.Getpid()}
	if runtime.GOOS != "linux" {
		return identity
	}
	identity.MachineID = readFirstNonEmpty("/etc/machine-id", "/var/lib/dbus/machine-id")
	if data, err := os.ReadFile("/proc/sys/kernel/random/boot_id"); err == nil {
		identity.BootID = strings.TrimSpace(string(data))
	}
	identity.PIDNamespace, _ = os.Readlink("/proc/self/ns/pid")
	identity.StartTicks, _ = processStartTicks(identity.PID)
	return identity
}

func ownerProcessExited(lease OwnerLeaseModel) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	return ownerProcessExitedWithIdentity(lease, currentOwnerProcessIdentity(), processStartTicks)
}

// ownerProcessExitedWithIdentity separates the identity comparison from /proc
// access so container environments without /etc/machine-id can still prove
// process death. Linux boot ID is unique per kernel boot, and the PID namespace
// plus process start ticks disambiguate a PID from a different namespace or a
// reused PID. When a machine ID was recorded, it remains an additional required
// consistency check.
func ownerProcessExitedWithIdentity(
	lease OwnerLeaseModel,
	current ownerProcessIdentity,
	readStartTicks func(int) (uint64, error),
) bool {
	if lease.ProcessPID <= 0 || lease.ProcessBootID == "" ||
		lease.ProcessPIDNamespace == "" || lease.ProcessStartTicks == 0 {
		return false
	}
	if lease.ProcessMachineID != "" &&
		(current.MachineID == "" || current.MachineID != lease.ProcessMachineID) {
		return false
	}
	if current.BootID == "" || current.BootID != lease.ProcessBootID {
		return false
	}
	if current.PIDNamespace == "" || current.PIDNamespace != lease.ProcessPIDNamespace {
		return false
	}
	startTicks, err := readStartTicks(lease.ProcessPID)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil {
		return false
	}
	return startTicks != lease.ProcessStartTicks
}

func readFirstNonEmpty(paths ...string) string {
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err == nil {
			if value := strings.TrimSpace(string(data)); value != "" {
				return value
			}
		}
	}
	return ""
}

func processStartTicks(pid int) (uint64, error) {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, err
	}
	stat := string(data)
	closeParen := strings.LastIndex(stat, ")")
	if closeParen < 0 {
		return 0, fmt.Errorf("parse process %d stat: missing command terminator", pid)
	}
	fields := strings.Fields(stat[closeParen+1:])
	if len(fields) == 0 {
		return 0, fmt.Errorf("parse process %d stat: missing state", pid)
	}
	// A killed child may remain briefly as a zombie until its parent reaps it.
	// Zombies and dead tasks cannot renew a lease and are safe to replace.
	if fields[0] == "Z" || fields[0] == "X" {
		return 0, os.ErrNotExist
	}
	if len(fields) <= 19 {
		return 0, fmt.Errorf("parse process %d stat: missing start time", pid)
	}
	startTicks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse process %d start time: %w", pid, err)
	}
	return startTicks, nil
}
