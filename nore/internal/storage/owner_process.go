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
	if runtime.GOOS != "linux" || lease.ProcessPID <= 0 ||
		lease.ProcessMachineID == "" || lease.ProcessBootID == "" ||
		lease.ProcessPIDNamespace == "" || lease.ProcessStartTicks == 0 {
		return false
	}
	machineID := readFirstNonEmpty("/etc/machine-id", "/var/lib/dbus/machine-id")
	if machineID == "" || machineID != lease.ProcessMachineID {
		return false
	}
	bootData, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return false
	}
	bootID := strings.TrimSpace(string(bootData))
	if bootID == "" {
		return false
	}
	if bootID != lease.ProcessBootID {
		// A different boot ID could be a different machine sharing the same
		// storage, not necessarily a reboot of this host. Keep the lease
		// protected until its TTL expires.
		return false
	}
	pidNamespace, err := os.Readlink("/proc/self/ns/pid")
	if err != nil || pidNamespace != lease.ProcessPIDNamespace {
		return false
	}
	startTicks, err := processStartTicks(lease.ProcessPID)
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
