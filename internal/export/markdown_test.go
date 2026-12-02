package export

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/model"
)

func due(s string) *time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.UTC)
	if err != nil {
		panic(err)
	}
	return &t
}

func goldenView() core.View {
	read := model.Item{Text: "read RFC", Kind: model.KindTodo, Priority: model.PriorityHigh}
	deploy := model.Item{Text: "check\ndeploy", Kind: model.KindReminder, DueAt: due("2026-11-26 17:00")}
	standup := model.Item{Text: "standup", Kind: model.KindReminder, DueAt: due("2026-11-30 10:00"), RRule: "FREQ=WEEKLY;BYDAY=MO"}
	deploy.Tags = []string{"backend"}
	weekday := model.Item{Text: "weekday sync", Priority: model.PriorityMedium, DueAt: due("2026-12-01 09:00"), RRule: "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", Tags: []string{"backend"}}
	odd := model.Item{Text: "odd one", Priority: model.PriorityLow, DueAt: due("2026-12-02 09:00"), RRule: "FREQ=MONTHLY", Tags: []string{"backend"}}
	priya := model.Item{Text: "Reply to Priya: can you review the doc?", Reply: true, Source: "Teams", Priority: model.PriorityHigh}
	sam := model.Item{Text: "Reply to Sam", Reply: true}
	return core.View{
		Waiting: []core.PersonGroup{
			{Person: "Priya", Items: []model.Item{priya}},
			{Person: "Sam", Items: []model.Item{sam}},
		},
		Tags: []core.TagGroup{
			{Tag: "inbox", Items: []model.Item{read, deploy, standup}},
			{Tag: "backend", Items: []model.Item{deploy, weekday, odd}},
			{Tag: "empty", Items: nil},
		},
		Done: []model.Item{
			{Text: "fix flaky test", Tags: []string{"backend"}},
			{Text: "ship it", Tags: []string{"backend", "infra"}},
			{Text: "plain done"},
		},
	}
}

func TestMarkdownGolden(t *testing.T) {
	got := Markdown(goldenView(), time.UTC)
	want, err := os.ReadFile("testdata/golden.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestMarkdownEmptyAndLoc(t *testing.T) {
	if got := string(Markdown(core.View{}, time.UTC)); got != "# Awesome Reminder\n" {
		t.Fatalf("empty: %q", got)
	}
	loc := time.FixedZone("x", 2*3600)
	v := core.View{Tags: []core.TagGroup{{Tag: "a", Items: []model.Item{{Text: "t", DueAt: due("2026-11-26 17:00")}}}}}
	want := "# Awesome Reminder\n\n## #a\n- [ ] t (due 2026-11-26 19:00)\n"
	if got := string(Markdown(v, loc)); got != want {
		t.Fatalf("got %q", got)
	}
}

func TestWriteAtomicReplaces(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "dir", "todo.md")
	if err := WriteAtomic(p, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(p, []byte("two")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "two" {
		t.Fatalf("got %q", b)
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 1 {
		t.Fatalf("leftover files: %v", ents)
	}
}

func TestExporterDebounces(t *testing.T) {
	p := filepath.Join(t.TempDir(), "todo.md")
	var views atomic.Int32
	e := NewExporter(func() string { return p }, func() (core.View, error) {
		views.Add(1)
		return goldenView(), nil
	}, nil, time.UTC, 30*time.Millisecond)
	defer e.Close()
	e.Trigger()
	e.Trigger()
	e.Trigger()
	time.Sleep(200 * time.Millisecond)
	if n := views.Load(); n != 1 {
		t.Fatalf("view calls = %d, want 1", n)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
}

func TestExporterDisabledPath(t *testing.T) {
	dir := t.TempDir()
	var views atomic.Int32
	e := NewExporter(func() string { return "" }, func() (core.View, error) {
		views.Add(1)
		return core.View{}, nil
	}, nil, time.UTC, 20*time.Millisecond)
	defer e.Close()
	e.Trigger()
	time.Sleep(120 * time.Millisecond)
	if views.Load() != 0 {
		t.Fatal("view called with empty path")
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatal("unexpected files")
	}
}

// I6: Quit right after a change must not lose it; Close writes a pending
// export before returning and ignores later triggers.
func TestExporterCloseFlushesPending(t *testing.T) {
	p := filepath.Join(t.TempDir(), "todo.md")
	var views atomic.Int32
	e := NewExporter(func() string { return p }, func() (core.View, error) {
		views.Add(1)
		return core.View{}, nil
	}, nil, time.UTC, time.Hour)
	e.Trigger()
	e.Close()
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("pending export not written on Close: %v", err)
	}
	e.Trigger()
	e.Close()
	if n := views.Load(); n != 1 {
		t.Fatalf("view calls = %d, want 1", n)
	}
}

func TestExporterCloseWithNothingPending(t *testing.T) {
	p := filepath.Join(t.TempDir(), "todo.md")
	var views atomic.Int32
	e := NewExporter(func() string { return p }, func() (core.View, error) {
		views.Add(1)
		return core.View{}, nil
	}, nil, time.UTC, 20*time.Millisecond)
	e.Close()
	if _, err := os.Stat(p); err == nil || views.Load() != 0 {
		t.Fatal("Close wrote with nothing pending")
	}

	// An export that already ran is not repeated by Close.
	p2 := filepath.Join(t.TempDir(), "todo.md")
	e2 := NewExporter(func() string { return p2 }, func() (core.View, error) {
		views.Add(1)
		return core.View{}, nil
	}, nil, time.UTC, 10*time.Millisecond)
	e2.Trigger()
	deadline := time.Now().Add(2 * time.Second)
	for views.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	e2.Close()
	if n := views.Load(); n != 1 {
		t.Fatalf("view calls = %d, want 1", n)
	}
}

func goldenNotes() []core.NoteGroup {
	restart := model.Item{Text: "restart worker", Tags: []string{"pmx"}, Description: "```\nsystemctl restart worker\n```\n"}
	idea := model.Item{Text: "idea", Tags: []string{"inbox"}}
	return []core.NoteGroup{
		{Tag: "inbox", Notes: []model.Item{idea}},
		{Tag: "pmx", Notes: []model.Item{restart}},
	}
}

func TestNotesMarkdownGolden(t *testing.T) {
	got := NotesMarkdown(goldenNotes())
	want, err := os.ReadFile("testdata/notes_golden.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("mismatch\n--- got ---\n%q\n--- want ---\n%q", got, want)
	}
}

func TestExporterWritesNotes(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "todo.md")
	e := NewExporter(func() string { return p }, func() (core.View, error) { return goldenView(), nil },
		func() ([]core.NoteGroup, error) { return goldenNotes(), nil }, time.UTC, time.Hour)
	e.Trigger()
	e.Close()
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "notes.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != string(NotesMarkdown(goldenNotes())) {
		t.Fatalf("notes.md = %q", b)
	}
}

func TestExporterNoNotesLeavesFileAlone(t *testing.T) {
	dir := t.TempDir()
	np := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(np, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewExporter(func() string { return filepath.Join(dir, "todo.md") }, func() (core.View, error) { return core.View{}, nil },
		func() ([]core.NoteGroup, error) { return []core.NoteGroup{}, nil }, time.UTC, time.Hour)
	e.Trigger()
	e.Close()
	if b, _ := os.ReadFile(np); string(b) != "keep" {
		t.Fatalf("notes.md = %q", b)
	}
}
