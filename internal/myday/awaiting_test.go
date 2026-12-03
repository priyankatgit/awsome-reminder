package myday

import (
	"slices"
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/model"
)

// awaiting is an open "Waiting on them" item (made-up fixture).
func awaiting(id, person, what string, due *time.Time, sent time.Time) model.Item {
	it := task(id, due)
	it.MailKind, it.OwedTo, it.CreatedAt = model.MailKindAwaiting, person, sent
	first, _, _ := strings.Cut(person, " ")
	it.Text = "Waiting on " + first + ": " + what
	return it
}

func TestBuildAwaitingOnly(t *testing.T) {
	items := []model.Item{
		awaiting("chase-now", "David Roe", "confirm the go-live date", ptr(at(8, 0)), now.Add(-4*24*time.Hour)),
		awaiting("chase-later", "Sam", "send the logo", ptr(at(24+9, 0)), now.Add(-time.Hour)),
		awaiting("chase-tonight", "David Roe", "sign the form", ptr(at(23, 0)), now.Add(-2*time.Hour)),
		task("due", ptr(at(11, 0))),
	}
	d := build(items, Calendar{})
	eq(t, "due", ids(d.Due), []string{"due"})
	if len(d.Waiting) != 0 {
		t.Fatalf("waiting %+v", d.Waiting)
	}
	if d.Counts != (Counts{Due: 1, Awaiting: 2}) {
		t.Fatalf("counts %+v", d.Counts)
	}
	var got []string
	for _, g := range d.Awaiting {
		for _, it := range g.Items {
			got = append(got, g.Person+":"+it.ID)
		}
	}
	eq(t, "awaiting", got, []string{"David Roe:chase-now", "David Roe:chase-tonight", "Sam:chase-later"})

	if e := build(nil, Calendar{}); e.Awaiting == nil {
		t.Fatal("Awaiting must never be nil")
	}
}

func TestLinesAwaiting(t *testing.T) {
	items := []model.Item{
		awaiting("a", "David Roe", "confirm the go-live date", ptr(at(8, 0)), time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)),
		awaiting("b", "Sam", "send the logo", ptr(at(24+9, 0)), now.Add(-time.Hour)), // tomorrow: no line
		awaiting("c", "Ana", "approve the invoice", ptr(at(16, 0)), time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)),
	}
	d := build(items, Calendar{})
	got := withoutFree(Lines(d, now))
	want := []string{
		"now 10:12",
		"waiting on David since Thu: confirm the go-live date",
		"waiting on Ana since Fri 20 Nov: approve the invoice",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Lines:\n got %q\nwant %q", got, want)
	}
}

// A snooze that brings the chase time into today counts, like other items.
func TestAwaitingUsesEffectiveTime(t *testing.T) {
	snoozed := awaiting("snoozed", "David Roe", "confirm the go-live date", ptr(at(24+12, 0)), now.Add(-48*time.Hour))
	snoozed.SnoozeUntil = ptr(at(11, 0))
	plain := awaiting("plain", "Sam", "send the logo", ptr(at(24+12, 0)), now.Add(-48*time.Hour))
	d := build([]model.Item{snoozed, plain}, Calendar{})
	if d.Counts.Awaiting != 1 {
		t.Fatalf("counts %+v", d.Counts)
	}
	got := withoutFree(Lines(d, now))
	want := []string{"now 10:12", "waiting on David since Sat: confirm the go-live date"}
	if !slices.Equal(got, want) {
		t.Errorf("Lines:\n got %q\nwant %q", got, want)
	}
}

// withoutFree drops the free-time lines (tested with the gaps), so these
// tests look only at the awaiting lines.
func withoutFree(lines []string) []string {
	return slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(l, "free: ") })
}
