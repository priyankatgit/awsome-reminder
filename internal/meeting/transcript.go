package meeting

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"awesome-reminder/internal/voice"
)

// Speaker labels in the script.
const (
	WhoMe     = "Me"
	WhoOthers = "Others"
)

// DefaultSubject names a meeting the calendar does not know.
const DefaultSubject = "Teams call"

// Tag is the tag every meeting task carries.
const Tag = "meeting"

// Line is one line of the merged script.
type Line struct {
	At   time.Time `json:"at"`
	Who  string    `json:"who"` // WhoMe or WhoOthers
	Text string    `json:"text"`
}

// Merge interleaves the two streams' pieces by time (the recording started
// at start). At the same instant Me comes first.
func Merge(start time.Time, me, others []voice.Piece) []Line {
	lines := make([]Line, 0, len(me)+len(others))
	for _, p := range others {
		lines = append(lines, Line{start.Add(p.Start), WhoOthers, p.Text})
	}
	theirs := slices.Clone(lines)
	for _, p := range me {
		// The meeting's sound heard by the microphone (no headset) is
		// Others' words, not the user's: dropped.
		if l := (Line{start.Add(p.Start), WhoMe, p.Text}); !IsEcho(l, theirs) {
			lines = append(lines, l)
		}
	}
	slices.SortStableFunc(lines, func(a, b Line) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return cmp.Compare(whoRank(a.Who), whoRank(b.Who))
	})
	return lines
}

func whoRank(w string) int {
	if w == WhoMe {
		return 0
	}
	return 1
}

// TaskPrefix is the start of every task title for a meeting with this
// subject: "Meeting: Teams call (".
func TaskPrefix(subject string) string {
	subject = strings.Join(strings.Fields(subject), " ")
	if subject == "" {
		subject = DefaultSubject
	}
	return "Meeting: " + subject + " ("
}

// TaskText is the meeting task's title: "Meeting: Teams call (Mon 1 Dec, 11:30)".
func TaskText(subject string, start time.Time) string {
	return TaskPrefix(subject) + start.Format("Mon 2 Jan, 15:04") + ")"
}

// TranscriptMarkdown is the transcript.md attachment: the title, then one
// paragraph per line, "[11:32] Me: …", in the local time of the lines.
func TranscriptMarkdown(title string, lines []Line) string {
	var b strings.Builder
	b.WriteString("# " + title + "\n")
	for _, l := range lines {
		fmt.Fprintf(&b, "\n[%s] %s: %s\n", l.At.Format("15:04"), l.Who, strings.Join(strings.Fields(l.Text), " "))
	}
	return b.String()
}

// ProgressDescription is the task's description while it transcribes.
func ProgressDescription(pct int) string {
	return fmt.Sprintf("_Transcribing… %d%%_", min(max(pct, 0), 100))
}

// PausedDescription is the description while transcription waits (no
// speech engine yet, or it failed and will retry).
func PausedDescription(pct int, why string) string {
	return fmt.Sprintf("_Transcribing… %d%% · paused: %s_", min(max(pct, 0), 100), why)
}

// AINote asks for the local AI when there is no outcome extractor.
const AINote = "_Local AI adds a summary and action items when it is installed and Summaries is on (Settings › AI)._"

// FinalDescription is the description once the transcript is saved:
// "_Transcribed · 42 min · 128 lines_", the transcript link, then (aiNote)
// the hint about the local AI. attID "" (nothing was said) gives no link.
func FinalDescription(attID string, dur time.Duration, lines int, aiNote bool) string {
	var b strings.Builder
	if attID == "" {
		fmt.Fprintf(&b, "_No speech was transcribed · %s_", durLabel(dur))
	} else {
		fmt.Fprintf(&b, "_Transcribed · %s · %d %s_\n\n[Transcript](att:%s)", durLabel(dur), lines, plural(lines, "line", "lines"), attID)
	}
	if aiNote && attID != "" {
		b.WriteString("\n\n" + AINote)
	}
	return b.String()
}

// durLabel: "42 min", "1 h 5 min", "under a minute".
func durLabel(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	switch {
	case m < 1:
		return "under a minute"
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m%60 == 0:
		return fmt.Sprintf("%d h", m/60)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// ProgressLeftDescription is ProgressDescription with the time left, when
// known (left >= 0): "_Transcribing… 12% · about 9 min left_".
func ProgressLeftDescription(pct int, left time.Duration) string {
	if left < 0 {
		return ProgressDescription(pct)
	}
	pct = min(max(pct, 0), 100)
	if m := int(left.Round(time.Minute) / time.Minute); m >= 1 {
		return fmt.Sprintf("_Transcribing… %d%% · about %d min left_", pct, m)
	}
	return fmt.Sprintf("_Transcribing… %d%% · less than a minute left_", pct)
}
