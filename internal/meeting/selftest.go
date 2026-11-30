package meeting

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"awesome-reminder/internal/voice"
)

// SelfTest is the hidden "--meeting-capture-test <seconds> <dir>" mode for
// the manual check: it prints one probe sample, records both streams into
// dir for the given time, then prints each stream's length and loudness.
// It never touches the data folder. It returns the exit code.
func SelfTest(args []string, out io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(out, "usage: --meeting-capture-test <seconds> <dir>")
		return 2
	}
	secs, err := strconv.Atoi(args[0])
	if err != nil || secs <= 0 {
		fmt.Fprintln(out, "seconds must be a positive number")
		return 2
	}
	dir := args[1]
	if !Supported() {
		fmt.Fprintln(out, "meeting notes are not supported on this system")
		return 1
	}
	s, err := NewProbe().Sample()
	fmt.Fprintf(out, "probe: teams render=%v mic=%v device=%q err=%v\n", s.Render, s.Mic, s.Device, err)
	t0 := time.Now()
	c, err := NewCapturer().Start(dir, s.Device, t0)
	if err != nil {
		fmt.Fprintf(out, "start: %v\n", err)
		return 1
	}
	time.Sleep(time.Duration(secs) * time.Second)
	lv, _ := c.(interface{ Levels() (float64, float64) })
	me, others, err := c.Stop()
	fmt.Fprintf(out, "stopped after %v, err=%v\n", time.Since(t0).Round(time.Millisecond), err)
	if lv != nil {
		m, o := lv.Levels()
		fmt.Fprintf(out, "rms: me=%.4f others=%.4f\n", m, o)
	}
	for _, stream := range []struct {
		name  string
		files []string
	}{{StreamMe, me}, {StreamOthers, others}} {
		var n int
		for _, f := range stream.files {
			pcm, err := voice.ReadWAV(dir + string(os.PathSeparator) + f)
			if err != nil {
				fmt.Fprintf(out, "%s: %s: %v\n", stream.name, f, err)
				continue
			}
			n += len(pcm)
		}
		fmt.Fprintf(out, "%s: %d file(s), %.1f s\n", stream.name, len(stream.files), float64(n)/Rate)
	}
	return 0
}
