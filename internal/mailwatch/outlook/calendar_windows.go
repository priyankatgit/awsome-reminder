//go:build windows

package outlook

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"syscall"
	"time"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"

	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/myday"
)

const (
	olResponseDeclined           = 4
	olNonMeeting                 = 0
	olMeetingCanceled            = 5
	olMeetingReceivedAndCanceled = 7
	// maxOccurrences bounds one calendar read.
	maxOccurrences = 200
)

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	procGetDateFormatEx = kernel32.NewProc("GetDateFormatEx")
	procGetTimeFormatEx = kernel32.NewProc("GetTimeFormatEx")
	dateShortDate       = uintptr(1) // DATE_SHORTDATE
	timeNoSeconds       = uintptr(2) // TIME_NOSECONDS
	errNoDateFormat     = errors.New("could not format a date for Outlook")
)

// jetDate writes t (local time) the way Outlook's Restrict reads dates: the
// user's own short date and time format, since the Jet date parser follows
// the regional settings.
func jetDate(t time.Time) (string, error) {
	l := t.In(time.Local)
	st := syscall.Systemtime{Year: uint16(l.Year()), Month: uint16(l.Month()), Day: uint16(l.Day()),
		Hour: uint16(l.Hour()), Minute: uint16(l.Minute()), DayOfWeek: uint16(l.Weekday())}
	var d, tm [128]uint16
	if n, _, _ := procGetDateFormatEx.Call(0, dateShortDate, uintptr(unsafe.Pointer(&st)), 0,
		uintptr(unsafe.Pointer(&d[0])), uintptr(len(d)), 0); n == 0 {
		return "", errNoDateFormat
	}
	if n, _, _ := procGetTimeFormatEx.Call(0, timeNoSeconds, uintptr(unsafe.Pointer(&st)), 0,
		uintptr(unsafe.Pointer(&tm[0])), uintptr(len(tm))); n == 0 {
		return "", errNoDateFormat
	}
	return syscall.UTF16ToString(d[:]) + " " + syscall.UTF16ToString(tm[:]), nil
}

// Meetings reads the default calendar's occurrences overlapping [from, to)
// (it implements the calendar reader for meetwatch).
func (r *Reader) Meetings(ctx context.Context, from, to time.Time) ([]myday.Meeting, error) {
	var out []myday.Meeting
	err := r.Do(ctx, func(ss *Session) error {
		var err error
		out, err = ss.Meetings(from, to)
		return err
	})
	return out, err
}

// Meetings lists the occurrences overlapping [from, to): recurring series
// expanded (Sort by Start, IncludeRecurrences, then Restrict), declined and
// cancelled ones left out, at most maxOccurrences.
func (ss *Session) Meetings(from, to time.Time) ([]myday.Meeting, error) {
	cal, err := ss.Folder(FolderCalendar)
	if err != nil {
		return nil, err
	}
	items, err := ss.s.obj(cal, false, "Items")
	if err != nil {
		return nil, classify("Calendar.Items", err)
	}
	if err := call(items, "Sort", "[Start]"); err != nil {
		return nil, classify("Items.Sort", err)
	}
	if v, err := oleutil.PutProperty(items, "IncludeRecurrences", true); err != nil {
		return nil, classify("IncludeRecurrences", err)
	} else {
		v.Clear()
	}
	f, err := jetDate(from)
	if err != nil {
		return nil, err
	}
	t, err := jetDate(to)
	if err != nil {
		return nil, err
	}
	restricted, err := ss.s.obj(items, true, "Restrict", fmt.Sprintf("[Start] < '%s' AND [End] > '%s'", t, f))
	if err != nil {
		return nil, classify("Items.Restrict", err)
	}
	me, _ := ss.Me() // the user's own addresses; a failure only means they are not filtered out
	out := []myday.Meeting{}
	method := "GetFirst"
	for range maxOccurrences {
		if err := ss.ctx.Err(); err != nil {
			return nil, err
		}
		var s scope // one appointment's objects, released as we go
		appt, err := s.obj(restricted, true, method)
		method = "GetNext"
		if err != nil {
			s.release()
			var oe *ole.OleError
			// A real COM failure (busy, blocked…) is not the end of the list;
			// S_FALSE is how Invoke reports "no more items" here.
			if errors.As(err, &oe) && hresult(err) != hrSFalse {
				return nil, classify("Items."+method, err)
			}
			return out, nil // no object: the end of the list
		}
		m, keep, stop, err := meeting(&s, appt, to, me)
		s.release()
		if err != nil {
			return nil, err
		}
		if stop {
			return out, nil
		}
		if keep {
			out = append(out, m)
		}
	}
	log.Printf("outlook: calendar read stopped at %d occurrences", maxOccurrences)
	return out, nil
}

// meeting reads one appointment. keep is false for declined or cancelled
// ones; stop once they start at or after to.
func meeting(s *scope, appt *ole.IDispatch, to time.Time, me []string) (m myday.Meeting, keep, stop bool, err error) {
	sv, err := value(appt, false, "Start")
	if err != nil {
		return m, false, false, classify("Start", err)
	}
	m.Start = asLocalTime(sv)
	if !m.Start.Before(to) {
		return m, false, true, nil
	}
	ev, _ := value(appt, false, "End")
	m.End = asLocalTime(ev)
	resp, _ := num(appt, "ResponseStatus")
	status, _ := num(appt, "MeetingStatus")
	if resp == olResponseDeclined || status == olMeetingCanceled || status == olMeetingReceivedAndCanceled {
		return m, false, false, nil
	}
	gid, err := str(appt, "GlobalAppointmentID")
	if err != nil {
		return m, false, false, classify("GlobalAppointmentID", err) // a changing key would alert twice
	}
	if gid == "" {
		gid, _ = str(appt, "EntryID")
	}
	m.Key = gid + "|" + m.Start.Format(time.DateOnly)
	m.Subject, _ = str(appt, "Subject")
	m.Location, _ = str(appt, "Location")
	m.EntryID, _ = str(appt, "EntryID")
	if all, err := value(appt, false, "AllDayEvent"); err == nil {
		m.AllDay, _ = all.(bool)
	}
	solo := status == olNonMeeting
	var recips *ole.IDispatch
	var count int64
	if r, err := s.obj(appt, false, "Recipients"); err == nil {
		recips = r
		if n, err := num(recips, "Count"); err == nil {
			count = n
			if n <= 1 {
				solo = true
			}
		}
	}
	m.Solo = solo
	m.Attendees = []myday.Attendee{}
	m.Agenda = []string{}
	m.JoinURL = JoinURL(m.Location)
	timed := !m.AllDay
	prep := timed && !solo && recips != nil
	if prep {
		for i := int32(1); i <= int32(count) && i <= maxAttendees; i++ {
			rc, err := s.obj(recips, false, "Item", i)
			if err != nil {
				continue
			}
			typ, _ := num(rc, "Type")
			name, _ := str(rc, "Name")
			addr := propString(s, rc, propSMTPAddress)
			if !strings.Contains(addr, "@") {
				addr, _ = str(rc, "Address")
			}
			m.Attendees = addAttendee(m.Attendees, me, int32(typ), name, addr)
		}
	}
	if timed && (m.JoinURL == "" || prep) {
		body, err := str(appt, "Body")
		if err != nil {
			if c := classify("Body", err); errors.Is(c, mailwatch.ErrBlocked) {
				return m, false, false, c // never prompt again and again
			}
		} else {
			body = strings.ToValidUTF8(body, "")
			if m.JoinURL == "" {
				m.JoinURL = JoinURL(body)
			}
			if prep {
				m.Agenda = myday.AgendaLines(body)
			}
		}
	}
	return m, true, false, nil
}
