package core

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"awesome-reminder/internal/model"
)

func TestCaptureNoteLine(t *testing.T) {
	e := newEnv(t)
	it, err := e.c.Capture("note: deploy tomorrow 9am #pmx")
	if err != nil {
		t.Fatal(err)
	}
	if it.Kind != model.KindNote || it.Text != "deploy tomorrow 9am" || !reflect.DeepEqual(it.Tags, []string{"pmx"}) || it.DueAt != nil {
		t.Errorf("got %+v", it)
	}
}

func TestCaptureNoteEmpty(t *testing.T) {
	e := newEnv(t)
	if _, err := e.c.Capture("note:  #pmx"); !errors.Is(err, ErrEmpty) {
		t.Errorf("err = %v, want ErrEmpty", err)
	}
}

func TestCaptureNoteBody(t *testing.T) {
	e := newEnv(t)
	body := "```\nsudo systemctl restart w\n```"
	it, err := e.c.CaptureNote("note: restart worker", body)
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.st.Get(it.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Description != body || got.Kind != model.KindNote || !reflect.DeepEqual(got.Tags, []string{"inbox"}) {
		t.Errorf("got %+v", got)
	}
}

func TestPreviewNote(t *testing.T) {
	e := newEnv(t)
	p := e.c.Preview("note: deploy tomorrow 9am #pmx")
	if p.Kind != model.KindNote || p.Text != "deploy tomorrow 9am" || p.Human != "" || len(p.Alerts) != 0 ||
		p.DueAt != nil || p.Priority != "" || !reflect.DeepEqual(p.Tags, []string{"pmx"}) {
		t.Errorf("got %+v", p)
	}
	if p := e.c.Preview("NOTE: x"); p.Kind != model.KindNote || !reflect.DeepEqual(p.Tags, []string{"inbox"}) {
		t.Errorf("got %+v", p)
	}
}

func TestNotesGrouping(t *testing.T) {
	e := newEnv(t)
	for _, in := range []string{"note: b #pmx", "note: A #pmx", "note: c", "note: z #ops #pmx"} {
		if _, err := e.c.Capture(in); err != nil {
			t.Fatal(err)
		}
		e.now = e.now.Add(time.Second)
	}
	gs, err := e.c.Notes()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	var order []string
	for _, g := range gs {
		order = append(order, g.Tag)
		for _, n := range g.Notes {
			got[g.Tag] = append(got[g.Tag], n.Text)
		}
	}
	if !reflect.DeepEqual(order, []string{"inbox", "ops", "pmx"}) {
		t.Errorf("order = %v", order)
	}
	want := map[string][]string{"inbox": {"c"}, "ops": {"z"}, "pmx": {"A", "b", "z"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestNotesEmptyNotNil(t *testing.T) {
	e := newEnv(t)
	gs, err := e.c.Notes()
	if err != nil || gs == nil {
		t.Errorf("gs=%v err=%v", gs, err)
	}
}

func TestNoteRefusesTaskOps(t *testing.T) {
	e := newEnv(t)
	n, err := e.c.Capture("note: x")
	if err != nil {
		t.Fatal(err)
	}
	due := e.now.Add(time.Hour)
	ops := map[string]func() error{
		"Done":           func() error { _, err := e.c.Done(n.ID); return err },
		"DoneThrough":    func() error { _, err := e.c.DoneThrough(n.ID, due); return err },
		"DoneOccurrence": func() error { _, err := e.c.DoneOccurrence(n.ID, due); return err },
		"Snooze":         func() error { return e.c.Snooze(n.ID, "10m") },
		"StopRepeating":  func() error { return e.c.StopRepeating(n.ID) },
		"Reopen":         func() error { return e.c.Reopen(n.ID) },
		"SetDue":         func() error { _, err := e.c.SetDue(n.ID, &due); return err },
		"SetRepeat":      func() error { _, err := e.c.SetRepeat(n.ID, "daily"); return err },
		"SetPriority":    func() error { _, err := e.c.SetPriority(n.ID, "high"); return err },
	}
	for name, op := range ops {
		if err := op(); !errors.Is(err, ErrNotATask) {
			t.Errorf("%s: err = %v, want ErrNotATask", name, err)
		}
	}
	got, _ := e.st.Get(n.ID)
	if got.Kind != model.KindNote || got.DueAt != nil || got.Status != model.StatusOpen {
		t.Errorf("note changed: %+v", got)
	}
}

func TestNoteAllowedOps(t *testing.T) {
	e := newEnv(t)
	n, _ := e.c.Capture("note: x")
	if _, err := e.c.SetText(n.ID, "y"); err != nil {
		t.Error(err)
	}
	if _, err := e.c.SetTags(n.ID, []string{"a"}); err != nil {
		t.Error(err)
	}
	if _, err := e.c.SetDescription(n.ID, "d"); err != nil {
		t.Error(err)
	}
	if err := e.c.Delete(n.ID); err != nil {
		t.Error(err)
	}
	if err := e.c.Undelete(n.ID); err != nil {
		t.Error(err)
	}
	got, _ := e.st.Get(n.ID)
	if got.Kind != model.KindNote || got.Text != "y" || got.Status != model.StatusOpen {
		t.Errorf("got %+v", got)
	}
}

func TestUpdateNoteKeepsKind(t *testing.T) {
	e := newEnv(t)
	n, _ := e.c.Capture("note: x")
	it, err := e.c.Update(n.ID, "rename tomorrow #ops")
	if err != nil {
		t.Fatal(err)
	}
	if it.Text != "rename tomorrow" || !reflect.DeepEqual(it.Tags, []string{"ops"}) || it.Kind != model.KindNote || it.DueAt != nil {
		t.Errorf("got %+v", it)
	}
}

func TestNotesNeverNag(t *testing.T) {
	e := newEnv(t)
	if _, err := e.c.Capture("note: x"); err != nil {
		t.Fatal(err)
	}
	v, err := e.c.View()
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Upcoming) != 0 || len(v.Tags) != 0 || len(v.Done) != 0 || len(v.Waiting) != 0 {
		t.Errorf("view shows the note: %+v", v)
	}
	if c, _ := e.c.PendingCount(); c != 0 {
		t.Errorf("pending = %d", c)
	}
	if o, _ := e.c.OpenItems(); len(o) != 0 {
		t.Errorf("open = %v", o)
	}
}

func TestUpdateNoteDatePhraseTitle(t *testing.T) {
	e := newEnv(t)
	n, _ := e.c.Capture("note: x")
	it, err := e.c.Update(n.ID, "tomorrow #ops")
	if err != nil {
		t.Fatal(err)
	}
	if it.Text != "tomorrow" || !reflect.DeepEqual(it.Tags, []string{"ops"}) || it.Kind != model.KindNote || it.DueAt != nil {
		t.Errorf("got %+v", it)
	}
	it, err = e.c.Update(n.ID, "note: foo")
	if err != nil || it.Text != "foo" || it.Kind != model.KindNote {
		t.Errorf("got %+v err %v", it, err)
	}
	if _, err := e.c.Update(n.ID, "  #ops"); !errors.Is(err, ErrEmpty) {
		t.Errorf("err = %v, want ErrEmpty", err)
	}
}
