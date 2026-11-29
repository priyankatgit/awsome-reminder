package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/promise"
	"awesome-reminder/internal/voice"
)

// benchDay is a made-up day, in the compact lines My day passes.
var benchDay = []string{
	"Saturday 29 November, now 08:40",
	"09:30-09:45 meeting: Standup (Teams)",
	"11:30-12:15 meeting: Sprint planning (Teams)",
	"12:30-13:30 meeting: Client review with the pilot customer",
	"16:00-16:30 meeting: 1:1 with Jordan",
	"free: 13:30-16:00",
	"overdue since yesterday: Fix the scroll-to-bottom issue #web",
	"due 17:30: Promised Alex: send the access details (promise from email)",
	"due 18:00: Submit the expense report",
	"waiting on you: Sam, re: Request for access, 2 days",
	"waiting on you: Riya, re: Shipping costs, 5 hours",
}

// benchEmail is a made-up email for SummarizeEmail.
const benchEmail = `Subject: Pilot rollout next steps
From: Alex

Hi,

Thanks for the call yesterday. Before we can start the pilot we need three things from your side: the admin access details for the staging tenant, the updated pricing sheet, and a short note on how the data export works.
Could you send the access details by Monday? Legal wants the pricing sheet before their Wednesday review.

You mentioned you would check whether the export can run nightly; please let us know.

Thanks,
Alex`

type benchCase struct {
	Subject   string   `json:"subject"`
	Sentences []string `json:"sentences"`
	Promise   bool     `json:"promise"`
}

// TestRealModels runs the real llama-server on the fixtures, for choosing
// and re-checking the model by hand. It is skipped unless AR_AI_BENCH names
// a folder holding llama-server.exe (anywhere below it) and GGUF files; each
// GGUF found is measured. Run with -v -timeout 60m.
func TestRealModels(t *testing.T) {
	dir := os.Getenv("AR_AI_BENCH")
	if dir == "" {
		t.Skip("set AR_AI_BENCH to measure the real models")
	}
	var bin string
	var models []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		switch {
		case d.Name() == "llama-server.exe" && bin == "":
			bin = p
		case strings.HasSuffix(d.Name(), ".gguf"):
			models = append(models, p)
		}
		return nil
	})
	if bin == "" || len(models) == 0 {
		t.Fatalf("need llama-server.exe and *.gguf under %s", dir)
	}
	if only := os.Getenv("AR_AI_MODEL"); only != "" {
		var keep []string
		for _, m := range models {
			if strings.Contains(strings.ToLower(filepath.Base(m)), strings.ToLower(only)) {
				keep = append(keep, m)
			}
		}
		models = keep
	}
	b, err := os.ReadFile(filepath.Join("testdata", "promises.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []benchCase
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, model := range models {
		name := filepath.Base(model)
		e := NewServerEngine(EngineConfig{Bin: bin, Model: model, Threads: Threads(runtime.NumCPU()), StartTimeout: 5 * time.Minute, Busy: func() bool { return false }})
		m := benchManager(t, model, e)

		start := time.Now()
		if _, err := e.Chat(ctx, ChatRequest{System: "Reply with OK.", User: "Hi", MaxTokens: 4}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		t.Logf("%s: loaded and first reply in %v (threads %d)", name, time.Since(start).Round(time.Millisecond), Threads(runtime.NumCPU()))

		right, worst, total := 0, time.Duration(0), time.Duration(0)
		var wrong []string
		for _, c := range cases {
			s := time.Now()
			vs, err := m.Confirm(ctx, c.Subject, c.Sentences)
			d := time.Since(s)
			total += d
			worst = max(worst, d)
			if err != nil {
				t.Fatalf("%s %q: %v", name, c.Subject, err)
			}
			var v promise.Verdict
			for _, x := range vs {
				if x.IsPromise {
					v = x
				}
			}
			if v.IsPromise == c.Promise {
				right++
			} else {
				wrong = append(wrong, c.Sentences[len(c.Sentences)-1])
			}
			if v.IsPromise && os.Getenv("AR_AI_VERBOSE") != "" {
				t.Logf("    %q -> what=%q when=%q (%v)", c.Sentences[len(c.Sentences)-1], v.What, v.WhenPhrase, d.Round(time.Millisecond))
			}
		}
		t.Logf("%s: promises %d/%d = %.0f%%, per email avg %v, worst %v", name, right, len(cases),
			100*float64(right)/float64(len(cases)), (total / time.Duration(len(cases))).Round(time.Millisecond), worst.Round(time.Millisecond))
		for _, w := range wrong {
			t.Logf("    wrong: %q", w)
		}

		s := time.Now()
		sum, err := m.SummarizeDay(ctx, benchDay)
		if err != nil {
			t.Fatalf("%s day: %v", name, err)
		}
		t.Logf("%s: day summary in %v, %d words: %s", name, time.Since(s).Round(time.Millisecond), len(strings.Fields(sum)), sum)

		s = time.Now()
		bullets, err := m.SummarizeEmail(ctx, benchEmail)
		if err != nil {
			t.Fatalf("%s email: %v", name, err)
		}
		t.Logf("%s: email summary in %v: %q", name, time.Since(s).Round(time.Millisecond), bullets)

		t.Logf("%s: peak working set %s", name, peakMemory(e))
		e.Close()
	}
}

// benchManager is a Manager whose files look installed (the model is hard
// linked into a temp AI folder) and whose engine is e.
func benchManager(t *testing.T, model string, e Engine) *Manager {
	t.Helper()
	dir := t.TempDir()
	st, err := os.Stat(model)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(dir, "models"), 0o755)
	_ = os.MkdirAll(filepath.Join(dir, "engine-"+EngineRelease), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "engine-"+EngineRelease, okFile), []byte(EngineRelease), 0o644)
	if err := os.Link(model, filepath.Join(dir, "models", filepath.Base(model))); err != nil {
		t.Skipf("hard link the model into a temp folder: %v (use a folder on the same drive as TEMP)", err)
	}
	a, _ := EngineAsset("windows", "amd64")
	return NewManager(Config{
		Dir: dir, GOOS: "windows", GOARCH: "amd64", EngineAsset: &a,
		Model:     &ModelSpec{File: filepath.Base(model), Asset: voice.Asset{Size: st.Size()}},
		NewEngine: func(EngineConfig) Engine { return e },
	})
}

func peakMemory(e *ServerEngine) string {
	e.mu.Lock()
	p := e.proc
	e.mu.Unlock()
	if p == nil || runtime.GOOS != "windows" {
		return "?"
	}
	out, err := exec.Command("powershell", "-NoProfile", "-Command",
		"(Get-Process -Id "+strconv.Itoa(p.cmd.Process.Pid)+").PeakWorkingSet64").Output()
	if err != nil {
		return "?"
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	return strconv.FormatInt(n>>20, 10) + " MB"
}

// TestPinnedURLs checks the pinned downloads still exist with the pinned
// sizes (HEAD, following redirects). Skipped unless AR_AI_PINS=1; the
// SHA-256 values were checked against full downloads.
func TestPinnedURLs(t *testing.T) {
	if os.Getenv("AR_AI_PINS") != "1" {
		t.Skip("set AR_AI_PINS=1 to check the pinned URLs")
	}
	a, _ := EngineAsset("windows", "amd64")
	for _, asset := range []struct {
		url  string
		size int64
	}{{a.URL, a.Size}, {Model.Asset.URL, Model.Asset.Size}} {
		resp, err := http.Head(asset.url)
		if err != nil {
			t.Fatalf("%s: %v", asset.url, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ContentLength != asset.size {
			t.Errorf("%s: HTTP %d, %d bytes, want %d", asset.url, resp.StatusCode, resp.ContentLength, asset.size)
		}
	}
}
