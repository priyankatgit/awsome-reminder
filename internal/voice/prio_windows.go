package voice

import (
	"os"

	"golang.org/x/sys/windows"
)

// setLowPriority moves a process to below-normal priority, or back to
// normal. Failures are ignored: priority is a courtesy, not a requirement.
func setLowPriority(p *os.Process, low bool) {
	h, err := windows.OpenProcess(windows.PROCESS_SET_INFORMATION, false, uint32(p.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	class := uint32(windows.NORMAL_PRIORITY_CLASS)
	if low {
		class = windows.BELOW_NORMAL_PRIORITY_CLASS
	}
	_ = windows.SetPriorityClass(h, class)
}
