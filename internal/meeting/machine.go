package meeting

import "time"

// Signals is one look at the audio sessions: Teams plays audio (Render)
// and uses the microphone (Mic). Device is the render endpoint Teams plays
// on ("" = unknown: use the default), for the loopback capture.
type Signals struct {
	Render bool
	Mic    bool
	Device string
}

// Probe samples the Signals (every 5 s while the feature is on).
type Probe interface {
	Sample() (Signals, error)
}

// Timing of the stop rules.
const (
	// GoneAfter: a meeting has ended when Teams has played no audio for this long.
	GoneAfter = 60 * time.Second
	// MaxRecording is the hard cap on one recording.
	MaxRecording = 3 * time.Hour
	// CalendarGrace: a recording stops this long after its calendar meeting ends.
	CalendarGrace = 15 * time.Minute
	// MicGoneAfter: a declined or stopped meeting is over when Teams has not
	// used the microphone for this long (it lets go of it between calls,
	// while its audio session may stay up), so a back-to-back call is asked
	// about again.
	MicGoneAfter = 30 * time.Second
)

// Answers to the ask card.
const (
	AnswerTranscribe = "transcribe"
	AnswerSkip       = "skip"
	AnswerAlways     = "always"
)

// Why a recording stopped.
const (
	StopEnded    = "ended"    // Teams' audio went away
	StopUser     = "user"     // the Stop button
	StopCap      = "cap"      // 3 hours
	StopCalendar = "calendar" // 15 min after the calendar meeting
	StopDisabled = "disabled" // the feature was turned off
)

// State of the machine.
type State string

const (
	StateIdle      State = "idle"      // no meeting
	StateAsking    State = "asking"    // the ask card is up
	StateRecording State = "recording" // capturing
	// StateHolding: this meeting was declined or stopped; nothing happens
	// until it ends.
	StateHolding State = "holding"
)

// Effect is what the caller must do after a step. At most one of Start and
// Stop is set.
type Effect struct {
	Ask, Unask  bool   // show / withdraw the ask card of Session
	Start, Stop bool   // start / stop the capture of Session
	Always      bool   // the user chose "Always for Teams": save Mode
	Session     string // the session the effect is about
	Reason      string // Stop: one of the Stop* reasons
}

// Machine is the meeting session state machine: detect, ask, record, stop.
// It is pure (time comes in as arguments) and not safe for concurrent use.
type Machine struct {
	state      State
	session    string
	started    time.Time // when the recording started
	lastRender time.Time // when Teams last played audio
	lastMic    time.Time // when Teams last used the microphone
	calEnd     time.Time // the calendar meeting's end (zero: unknown)
	newID      func() string
}

// NewMachine returns an idle machine; newID names each new session.
func NewMachine(newID func() string) *Machine {
	return &Machine{state: StateIdle, newID: newID}
}

// State reports the current state and session ("" when idle).
func (m *Machine) State() (State, string) { return m.state, m.session }

// Started is when the current recording started.
func (m *Machine) Started() time.Time { return m.started }

// SetCalendarEnd records when the calendar meeting of the current session
// ends (zero: none known); the recording stops CalendarGrace after it.
func (m *Machine) SetCalendarEnd(t time.Time) { m.calEnd = t }

// Tick takes the latest Signals. A meeting starts when Teams both plays
// audio and uses the microphone; it ends GoneAfter after Teams last
// played audio.
func (m *Machine) Tick(now time.Time, s Signals, c Config) Effect {
	id := m.session
	if !c.Enabled {
		switch m.state {
		case StateRecording:
			m.reset()
			return Effect{Stop: true, Session: id, Reason: StopDisabled}
		case StateAsking:
			m.reset()
			return Effect{Unask: true, Session: id}
		}
		m.reset()
		return Effect{}
	}
	if s.Render {
		m.lastRender = now
	}
	if s.Mic {
		m.lastMic = now
	}
	gone := now.Sub(m.lastRender) >= GoneAfter
	switch m.state {
	case StateIdle:
		if !s.Render || !s.Mic {
			return Effect{}
		}
		m.session, m.lastRender, m.lastMic, m.calEnd = m.newID(), now, now, time.Time{}
		if c.Mode == ModeAlways {
			m.state, m.started = StateRecording, now
			return Effect{Start: true, Session: m.session}
		}
		m.state = StateAsking
		return Effect{Ask: true, Session: m.session}
	case StateAsking:
		if gone {
			m.reset()
			return Effect{Unask: true, Session: id}
		}
	case StateRecording:
		reason := ""
		switch {
		case gone:
			reason = StopEnded
		case now.Sub(m.started) >= MaxRecording:
			reason = StopCap
		case !m.calEnd.IsZero() && !now.Before(m.calEnd.Add(CalendarGrace)):
			reason = StopCalendar
		}
		if reason == "" {
			return Effect{}
		}
		if reason == StopEnded {
			m.reset()
		} else {
			m.state = StateHolding
		}
		return Effect{Stop: true, Session: id, Reason: reason}
	case StateHolding:
		if gone || now.Sub(m.lastMic) >= MicGoneAfter {
			m.reset()
		}
	}
	return Effect{}
}

// Answer applies the user's answer to the ask card of session. An answer
// for another session, or when no card is up, changes nothing.
func (m *Machine) Answer(now time.Time, session, answer string) Effect {
	if m.state != StateAsking || session != m.session {
		return Effect{}
	}
	switch answer {
	case AnswerTranscribe, AnswerAlways:
		m.state, m.started = StateRecording, now
		return Effect{Unask: true, Start: true, Always: answer == AnswerAlways, Session: session}
	case AnswerSkip:
		m.state = StateHolding
		return Effect{Unask: true, Session: session}
	}
	return Effect{}
}

// Stop ends the recording at the user's request; the meeting is then held
// (no new card) until it ends.
func (m *Machine) Stop() Effect {
	if m.state != StateRecording {
		return Effect{}
	}
	m.state = StateHolding
	return Effect{Stop: true, Session: m.session, Reason: StopUser}
}

// Abort drops a recording that could not start, holding the meeting.
func (m *Machine) Abort() {
	if m.state == StateRecording {
		m.state = StateHolding
	}
}

func (m *Machine) reset() {
	m.state, m.session, m.started, m.calEnd = StateIdle, "", time.Time{}, time.Time{}
}
