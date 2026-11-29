package main

import (
	"io"
	"os"
	"path/filepath"

	"awesome-reminder/internal/meeting"
)

// meetingSelfTest runs meeting.SelfTest, reporting to stdout and to
// <dir>/selftest.txt.
func meetingSelfTest(args []string) int {
	var out io.Writer = os.Stdout
	if len(args) == 2 {
		if err := os.MkdirAll(args[1], 0o755); err == nil {
			if f, err := os.Create(filepath.Join(args[1], "selftest.txt")); err == nil {
				defer f.Close()
				out = io.MultiWriter(os.Stdout, f)
			}
		}
	}
	return meeting.SelfTest(args, out)
}
