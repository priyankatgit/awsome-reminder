package meeting

import (
	"fmt"
	"testing"
	"time"
)

var (
	on    = Config{Enabled: true, Mode: ModeAsk}
	onAll = Config{Enabled: true, Mode: ModeAlways}
	live  = Signals{Render: true, Mic: true}
	quiet = Signals{}
	t0    = time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC)
)

func newTestMachine() *Machine {
	n := 0
	return NewMachine(func() string { n++; return fmt.Sprintf("s%d", n) })
}

// at is t0 plus seconds.
func at(s float64) time.Time { return t0.Add(time.Duration(s * float64(time.Second))) }

func TestMachineAsksOnce(t *testing.T) {
	m := newTestMachine()
	if e := m.Tick(at(0), live, on); !e.Ask || e.Session != "s1" {
		t.Fatalf("first tick %+v", e)
	}
	for i := 1; i < 20; i++ {
		if e := m.Tick(at(float64(5*i)), live, on); e != (Effect{}) {
			t.Fatalf("tick %d: %+v", i, e)
		}
	}
	if e := m.Answer(at(100), "s1", AnswerTranscribe); !e.Start || !e.Unask || e.Always {
		t.Fatalf("answer %+v", e)
	}
	if st, _ := m.State(); st != StateRecording {
		t.Fatal(st)
	}
	// A stale answer (another session) does nothing.
	if e := m.Answer(at(101), "s0", AnswerSkip); e != (Effect{}) {
		t.Fatalf("stale %+v", e)
	}
}

func TestMachineRenderWithoutMicDoesNotAsk(t *testing.T) {
	m := newTestMachine()
	for i := 0; i < 10; i++ {
		if e := m.Tick(at(float64(5*i)), Signals{Render: true}, on); e != (Effect{}) {
			t.Fatalf("render only: %+v", e)
		}
		if e := m.Tick(at(float64(5*i)+1), Signals{Mic: true}, on); e != (Effect{}) {
			t.Fatalf("mic only: %+v", e)
		}
	}
	// Off: nothing even in a call.
	if e := m.Tick(at(100), live, Config{Mode: ModeAlways}); e != (Effect{}) {
		t.Fatalf("disabled %+v", e)
	}
}

func TestMachineDeclineHoldsUntilMeetingEnds(t *testing.T) {
	m := newTestMachine()
	m.Tick(at(0), live, on)
	if e := m.Answer(at(5), "s1", AnswerSkip); !e.Unask || e.Start {
		t.Fatalf("skip %+v", e)
	}
	// The call goes on (Teams audio with gaps under 60 s): no new card.
	for s := 10.0; s < 600; s += 5 {
		sig := live
		if int(s)%50 < 30 {
			sig = Signals{Mic: true}
		}
		if e := m.Tick(at(s), sig, on); e != (Effect{}) {
			t.Fatalf("at %v: %+v", s, e)
		}
	}
	// 60 s of no Teams audio ends it; the next call asks again.
	m.Tick(at(700), quiet, on)
	if st, _ := m.State(); st != StateIdle {
		t.Fatalf("state %v", st)
	}
	if e := m.Tick(at(800), live, on); !e.Ask || e.Session != "s2" {
		t.Fatalf("next meeting %+v", e)
	}
}

func TestMachineAlwaysStartsAndStops60s(t *testing.T) {
	m := newTestMachine()
	if e := m.Tick(at(0), live, onAll); !e.Start || e.Ask {
		t.Fatalf("always %+v", e)
	}
	m.Tick(at(5), live, onAll)
	if e := m.Tick(at(64), quiet, onAll); e.Stop {
		t.Fatalf("stopped after 59 s: %+v", e)
	}
	if e := m.Tick(at(65), quiet, onAll); !e.Stop || e.Reason != StopEnded || e.Session != "s1" {
		t.Fatalf("stop %+v", e)
	}
	if st, _ := m.State(); st != StateIdle {
		t.Fatal(st)
	}
}

func TestMachineUserStopHolds(t *testing.T) {
	m := newTestMachine()
	m.Tick(at(0), live, onAll)
	if e := m.Stop(); !e.Stop || e.Reason != StopUser {
		t.Fatalf("stop %+v", e)
	}
	if e := m.Tick(at(10), live, onAll); e != (Effect{}) {
		t.Fatalf("restarted the same meeting: %+v", e)
	}
	if e := m.Stop(); e != (Effect{}) {
		t.Fatalf("second stop %+v", e)
	}
}

func TestMachineCap3h(t *testing.T) {
	m := newTestMachine()
	m.Tick(at(0), live, on)
	m.Answer(at(1), "s1", AnswerAlways)
	var e Effect
	for s := 5.0; s <= 3*3600+5; s += 5 {
		if e = m.Tick(at(s), live, on); e.Stop {
			break
		}
	}
	if !e.Stop || e.Reason != StopCap || !at(1).Add(MaxRecording).Before(at(3*3600+6)) {
		t.Fatalf("cap %+v", e)
	}
	if st, _ := m.State(); st != StateHolding {
		t.Fatal(st)
	}
}

func TestMachineCalendarEndPlus15(t *testing.T) {
	m := newTestMachine()
	m.Tick(at(0), live, onAll)
	m.SetCalendarEnd(at(1800))
	if e := m.Tick(at(1800+14*60), live, onAll); e.Stop {
		t.Fatalf("early %+v", e)
	}
	if e := m.Tick(at(1800+15*60), live, onAll); !e.Stop || e.Reason != StopCalendar {
		t.Fatalf("calendar %+v", e)
	}
}

func TestMachineAskWithdrawnWhenMeetingEnds(t *testing.T) {
	m := newTestMachine()
	m.Tick(at(0), live, on)
	if e := m.Tick(at(61), quiet, on); !e.Unask || e.Session != "s1" {
		t.Fatalf("withdraw %+v", e)
	}
	if e := m.Answer(at(62), "s1", AnswerTranscribe); e != (Effect{}) {
		t.Fatalf("late answer %+v", e)
	}
	// Turning the feature off mid-recording stops it.
	m.Tick(at(100), live, onAll)
	if e := m.Tick(at(105), live, Config{}); !e.Stop || e.Reason != StopDisabled {
		t.Fatalf("disable %+v", e)
	}
}

func TestMachineBackToBackCallIsAskedAgain(t *testing.T) {
	m := newTestMachine()
	m.Tick(at(0), live, on)
	m.Answer(at(1), "s1", AnswerSkip)
	// The first call ends: Teams lets go of the mic, its audio session stays.
	if e := m.Tick(at(10), Signals{Render: true}, on); e != (Effect{}) {
		t.Fatalf("%+v", e)
	}
	m.Tick(at(41), Signals{Render: true}, on)
	if st, _ := m.State(); st != StateIdle {
		t.Fatalf("still %v after 30 s without the mic", st)
	}
	if e := m.Tick(at(45), live, on); !e.Ask || e.Session != "s2" {
		t.Fatalf("the next call: %+v", e)
	}
}
