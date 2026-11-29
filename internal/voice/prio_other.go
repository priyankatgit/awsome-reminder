//go:build !windows

package voice

import (
	"os"
	"syscall"
)

// setLowPriority renices a process to 10, or back to 0. Failures are
// ignored: priority is a courtesy, not a requirement.
func setLowPriority(p *os.Process, low bool) {
	n := 0
	if low {
		n = 10
	}
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, p.Pid, n)
}
