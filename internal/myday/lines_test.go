package myday

import (
	"slices"
	"testing"
	"time"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/model"
)

func TestLines(t *testing.T) {
	loc := time.FixedZone("IST", 5*3600+1800)
	at := func(hm string) time.Time {
		t, _ := time.ParseInLocation("2006-01-02 15:04", "2026-11-29 "+hm, loc)
		return t
	}
	ptr := func(t time.Time) *time.Time { u := t.UTC(); return &u }
	now := at("10:00")
	d := Day{
		Meetings: []Meeting{
			{Subject: "Standup", Start: at("09:30").UTC(), End: at("09:45").UTC()},
			{Subject: " ", AllDay: true},
		},
		Gaps: []Gap{{Start: at("09:00"), End: at("09:30"), Past: true}, {Start: at("13:30"), End: at("16:00")}},
		Due: []model.Item{
			{Text: "Fix the scroll bug", DueAt: ptr(at("09:00"))},
			{Text: "Old report", DueAt: ptr(at("09:00").Add(-50 * time.Hour))},
			{Text: "Send the access details", DueAt: ptr(at("17:30")), Reply: true, OwedTo: "Alex"},
			{Text: "Plan the week"},
		},
		Waiting: []core.PersonGroup{
			{Person: "Sam", Items: []model.Item{{Text: "Request for access", CreatedAt: now.Add(-49 * time.Hour)}}},
			{Person: "", Items: []model.Item{{Text: "Shipping costs", CreatedAt: now.Add(-10 * time.Minute)}}},
		},
	}
	want := []string{
		"now 10:00",
		"09:30–09:45 meeting: Standup",
		"all day: (no subject)",
		"free: 13:30–16:00",
		"overdue since 09:00: Fix the scroll bug",
		"overdue since 2 days: Old report",
		"due 17:30: Send the access details (promise to Alex)",
		"to do: Plan the week",
		"waiting on you: Sam, re: Request for access, 2 days",
		"waiting on you: someone, re: Shipping costs, 1 hour",
	}
	if got := Lines(d, now); !slices.Equal(got, want) {
		t.Errorf("Lines:\n got %q\nwant %q", got, want)
	}
}
