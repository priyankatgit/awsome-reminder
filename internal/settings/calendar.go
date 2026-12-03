package settings

import (
	"fmt"
	"slices"
	"time"
)

// HeadsUpOptions are the allowed meeting heads-up times; 0 is off.
var HeadsUpOptions = []time.Duration{0, time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute}

// Calendar is the Outlook calendar configuration (My day's meetings and
// their heads-up alerts). On is per device, since Outlook is; the rest is
// shared.
type Calendar struct {
	On           bool          `json:"on"`
	HeadsUp      time.Duration `json:"headsUp"`      // nanoseconds before a meeting starts; 0 = no heads-up
	SkipSolo     bool          `json:"skipSolo"`     // no heads-up for appointments with no one else invited
	MorningBrief bool          `json:"morningBrief"` // the "Your day" card at the default time on working days
	MyDayMorning bool          `json:"myDayMorning"` // the list opens on My day before noon on working days
}

// CalendarShared is the synced part of Calendar. HeadsUp < 0 marks a
// document from a device that predates it (keep the local values).
type CalendarShared struct {
	HeadsUp      time.Duration
	SkipSolo     bool
	MorningBrief bool
	MyDayMorning bool
}

// DefaultCalendar: off, a 5-minute heads-up, solo appointments skipped, the
// morning brief on, and the list opening on List (My day in the morning off).
func DefaultCalendar() Calendar {
	return Calendar{HeadsUp: 5 * time.Minute, SkipSolo: true, MorningBrief: true}
}

// Shared returns the synced fields.
func (c Calendar) Shared() CalendarShared {
	return CalendarShared{c.HeadsUp, c.SkipSolo, c.MorningBrief, c.MyDayMorning}
}

// WithShared returns c with the synced fields replaced by p.
func (c Calendar) WithShared(p CalendarShared) Calendar {
	c.HeadsUp, c.SkipSolo, c.MorningBrief, c.MyDayMorning = p.HeadsUp, p.SkipSolo, p.MorningBrief, p.MyDayMorning
	return c
}

// Validate checks the heads-up time.
func (c Calendar) Validate() error {
	if !slices.Contains(HeadsUpOptions, c.HeadsUp) {
		return fmt.Errorf("calendar.headsUp: %v is not one of off, 1, 5, 10 or 15 minutes", c.HeadsUp)
	}
	return nil
}

// calendarWire is Calendar's JSON shape with optional fields, so settings
// saved before it existed get the defaults.
type calendarWire struct {
	On           bool   `json:"on"`
	HeadsUp      *int64 `json:"headsUp"`
	SkipSolo     *bool  `json:"skipSolo"`
	MorningBrief *bool  `json:"morningBrief"`
	MyDayMorning *bool  `json:"myDayMorning"`
}

func (c Calendar) toWire() *calendarWire {
	h := int64(c.HeadsUp)
	return &calendarWire{c.On, &h, &c.SkipSolo, &c.MorningBrief, &c.MyDayMorning}
}

func (w *calendarWire) toCalendar() Calendar {
	c := DefaultCalendar()
	if w == nil {
		return c
	}
	c.On = w.On
	if w.HeadsUp != nil {
		c.HeadsUp = time.Duration(*w.HeadsUp)
	}
	if w.SkipSolo != nil {
		c.SkipSolo = *w.SkipSolo
	}
	if w.MorningBrief != nil {
		c.MorningBrief = *w.MorningBrief
	}
	if w.MyDayMorning != nil {
		c.MyDayMorning = *w.MyDayMorning
	}
	return c
}
