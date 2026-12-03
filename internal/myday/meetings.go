package myday

import (
	"context"
	"time"
)

// CalendarState says whether today's meetings could be read.
type CalendarState string

const (
	// CalendarOK: the meetings are current.
	CalendarOK CalendarState = "ok"
	// CalendarOutlookClosed: classic Outlook isn't running; the meetings, if
	// any, are a cached copy from earlier today.
	CalendarOutlookClosed CalendarState = "outlookClosed"
	// CalendarOff: the user turned the calendar off.
	CalendarOff CalendarState = "off"
	// CalendarNotConnected: this build has no calendar reader (NoMeetings).
	CalendarNotConnected CalendarState = "notConnected"
)

// Meeting is one occurrence of a calendar appointment. Declined and
// cancelled meetings never reach here: the source leaves them out.
type Meeting struct {
	// Key identifies the occurrence (the appointment's global ID plus its
	// start), so a rescheduled meeting keeps its key.
	Key      string    `json:"key"`
	Subject  string    `json:"subject"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Location string    `json:"location"`
	// JoinURL is the online-meeting link; "" when there is none.
	JoinURL string `json:"joinUrl"`
	AllDay  bool   `json:"allDay"`
	// Solo: an appointment with no one else invited (no heads-up when
	// Settings › Calendar skips them).
	Solo bool `json:"solo"`
	// EntryID opens the appointment in Outlook.
	EntryID string `json:"entryId"`
	// Attendees are the other people invited (organizer included, rooms and
	// the user left out); empty for a solo meeting.
	Attendees []Attendee `json:"attendees"`
	// Agenda is up to three short lines from the invite body (see AgendaLines).
	Agenda []string `json:"agenda"`
}

// Calendar is what a MeetingsSource read.
type Calendar struct {
	State    CalendarState `json:"state"`
	Meetings []Meeting     `json:"meetings"`
}

// MeetingsSource reads the meetings that overlap [from, to). The classic
// Outlook reader implements it; until then NoMeetings does.
type MeetingsSource interface {
	Meetings(ctx context.Context, from, to time.Time) (Calendar, error)
}

// NoMeetings is the source of a build without a calendar reader: it always
// reports CalendarNotConnected.
type NoMeetings struct{}

// Meetings reports no meetings and CalendarNotConnected.
func (NoMeetings) Meetings(context.Context, time.Time, time.Time) (Calendar, error) {
	return Calendar{State: CalendarNotConnected, Meetings: []Meeting{}}, nil
}
