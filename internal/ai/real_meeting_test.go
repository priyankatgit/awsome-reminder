package ai

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestRealMeeting runs the meeting notes prompts on testdata/meeting.txt (an
// invented meeting) with the real model, by hand: AR_AI_BENCH as for
// TestRealModels, AR_AI_MODEL picks the GGUF (default: Llama).
func TestRealMeeting(t *testing.T) {
	dir := os.Getenv("AR_AI_BENCH")
	if dir == "" {
		t.Skip("set AR_AI_BENCH to run the real model")
	}
	only := strings.ToLower(os.Getenv("AR_AI_MODEL"))
	if only == "" {
		only = "llama"
	}
	var bin, model string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		switch {
		case err != nil || d.IsDir():
		case d.Name() == "llama-server.exe" && bin == "":
			bin = p
		case strings.HasSuffix(d.Name(), ".gguf") && strings.Contains(strings.ToLower(d.Name()), only):
			model = p
		}
		return nil
	})
	if bin == "" || model == "" {
		t.Fatalf("need llama-server.exe and a %s GGUF under %s", only, dir)
	}
	script, err := os.ReadFile(filepath.Join("testdata", "meeting.txt"))
	if err != nil {
		t.Fatal(err)
	}
	e := NewServerEngine(EngineConfig{Bin: bin, Model: model, Threads: Threads(runtime.NumCPU()), StartTimeout: 5 * time.Minute, Busy: func() bool { return false }})
	defer e.Close()
	m := benchManager(t, model, e)
	ctx := context.Background()
	start := time.Now()
	n, err := m.MeetingWindow(ctx, string(script))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("window (with model load) in %v", time.Since(start).Round(time.Millisecond))
	t.Logf("summary: %q", n.SummaryPoints)
	t.Logf("mine: %+v", n.MyActions)
	t.Logf("others: %+v", n.OthersActions)
	t.Logf("decisions: %q", n.Decisions)
	start = time.Now()
	b, err := m.MeetingSummary(ctx, append(n.SummaryPoints, n.SummaryPoints...))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("merge in %v: %q", time.Since(start).Round(time.Millisecond), b)

	// A full window: the test meeting repeated up to the budget, so the
	// prompt, the script and a full reply must fit the context.
	var full []string
	count := 0
	for count < MaxMeetingWindowWords-60 {
		for _, l := range strings.Split(strings.TrimSpace(string(script)), "\n") {
			full = append(full, l)
			count += LineWords(l) - 3
		}
	}
	start = time.Now()
	n, err = m.MeetingWindow(ctx, strings.Join(full, "\n"))
	if err != nil {
		t.Fatalf("full window (%d counted words, %d lines): %v", count, len(full), err)
	}
	t.Logf("full window (%d counted words, %d lines) in %v: %d mine, %d others, %d decisions",
		count, len(full), time.Since(start).Round(time.Millisecond), len(n.MyActions), len(n.OthersActions), len(n.Decisions))
}
