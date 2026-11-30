//go:build !windows

package ai

import (
	"os"
	"os/exec"
)

// lowPriority is a no-op: the AI engine is only offered on Windows. (Tests
// run the fake engine at normal priority.)
func lowPriority(cmd *exec.Cmd) {}

func afterStart(p *os.Process) (release func()) { return func() {} }
