package app

import (
	"context"
	"log"
	"time"

	"awesome-reminder/internal/myday"
)

// MyDayFocus is the focus ID that opens the list window on My day instead
// of an item (OpenMyDay). Item IDs are ULIDs, so it cannot collide.
const MyDayFocus = "myday"

// meetingsTimeout bounds one read of the calendar for My day.
const meetingsTimeout = 5 * time.Second

// MyDay returns today's view: due and overdue work, the replies owed,
// today's meetings with the free gaps between them, and the header counts.
// A calendar that fails to read reports CalendarOutlookClosed with no
// meetings; the rest of the day still shows.
func (s *Service) MyDay() (myday.Day, error) { return s.day() }

// OpenMyDay shows the list window on My day (the morning brief's button).
func (s *Service) OpenMyDay() { s.d.Windows.OpenList(MyDayFocus) }

// day builds My day from the store, the settings and the calendar.
func (s *Service) day() (myday.Day, error) {
	open, err := s.d.Core.OpenItems()
	if err != nil {
		return myday.Day{}, err
	}
	st, err := s.d.Core.Settings()
	if err != nil {
		return myday.Day{}, err
	}
	now, loc := s.d.Core.Now(), s.d.Core.Loc()
	local := now.In(loc)
	from := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	done, err := s.d.Core.DoneSince(from)
	if err != nil {
		return myday.Day{}, err
	}
	return myday.Build(myday.Input{Open: open, Done: done, Calendar: s.meetings(from, from.AddDate(0, 0, 1)), Settings: st, Now: now, Loc: loc}), nil
}

// dayLines is My day as compact lines for the local AI's day summary.
func (s *Service) dayLines() ([]string, error) {
	d, err := s.day()
	if err != nil {
		return nil, err
	}
	return myday.Lines(d, s.d.Core.Now().In(s.d.Core.Loc())), nil
}

// meetings reads [from, to) from the calendar source. Only the error's
// presence is logged, never meeting details.
func (s *Service) meetings(from, to time.Time) myday.Calendar {
	src := s.d.Meetings
	if src == nil {
		src = myday.NoMeetings{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), meetingsTimeout)
	defer cancel()
	cal, err := src.Meetings(ctx, from, to)
	if err != nil {
		log.Printf("my day: calendar read failed: %v", err)
		return myday.Calendar{State: myday.CalendarOutlookClosed, Meetings: []myday.Meeting{}}
	}
	if cal.Meetings == nil {
		cal.Meetings = []myday.Meeting{}
	}
	return cal
}
