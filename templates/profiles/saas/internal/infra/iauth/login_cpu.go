//go:build darwin || linux

package iauth

import (
	"time"

	"golang.org/x/sys/unix"
)

func init() {
	loginChecks = newLoginGate(cap(passwordSlots), processCPU)
}

// processCPU 读取本进程累计的用户态和内核态 CPU 时间，不包含等待调度的时间。
func processCPU() (time.Duration, bool) {
	var r unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &r); err != nil {
		return 0, false
	}
	return time.Duration(r.Utime.Nano() + r.Stime.Nano()), true
}
