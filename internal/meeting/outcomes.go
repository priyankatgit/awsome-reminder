package meeting

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"

	"awesome-reminder/internal/ai"
	"awesome-reminder/internal/parser"
	"awesome-reminder/internal/promise"
)

// Action is something the user committed to in a meeting.
type Action struct {
	What       string     `json:"what"`
	WhenPhrase string     `json:"whenPhrase"` // as said ("by Friday"), or ""
	Due        *time.Time `json:"due"`        // resolved, nil when none
	// TaskID is the action's own #meeting task once filed (due actions only).
	TaskID string `json:"taskId"`
}

// OtherAction is something another attendee committed to.
type OtherAction struct {
	Who  string `json:"who"` // a name if one was said, else ""
	What string `json:"what"`
}

// Outcomes is what a meeting yields besides its transcript.
type Outcomes struct {
	Summary   []string      `json:"summary"`
	Mine      []Action      `json:"mine"`
	Others    []OtherAction `json:"others"`
	Decisions []string      `json:"decisions"`
	// FromRules: no local AI; Mine holds the promise rules' candidates
	// from what the user said, and there is no summary.
	FromRules bool `json:"fromRules"`
}

// Empty reports outcomes with nothing to show.
func (o Outcomes) Empty() bool {
	return len(o.Summary)+len(o.Mine)+len(o.Others)+len(o.Decisions) == 0
}

// MeetingAI is the local model's meeting notes (ai.Manager).
type MeetingAI interface {
	MeetingWindow(ctx context.Context, script string) (ai.MeetingNotes, error)
	MeetingSummary(ctx context.Context, points []string) ([]string, error)
}

// Caps on the outcomes (ruling 3 of the phase 2 plan).
const (
	maxMine      = 10
	maxOthers    = 10
	maxDecisions = 8
	maxSummary   = 8
)

// Extractor is the OutcomeExtractor: the local model when it is available,
// else the promise rules on what the user said.
type Extractor struct {
	AI MeetingAI // nil: rules only
	// Times are the user's time settings for due phrases (end of day,
	// "next week"); nil uses the parser's defaults in the local zone.
	Times func() parser.Config
	// Words is the window size (default ai.MaxMeetingWindowWords).
	Words int
	// OnWindow reports progress: windows done of total.
	OnWindow func(done, total int)
}

func (x *Extractor) times() parser.Config {
	c := parser.Config{}
	if x.Times != nil {
		c = x.Times()
	}
	if c.Loc == nil {
		c.Loc = time.Local
	}
	if c.EndOfDay == (parser.Clock{}) {
		c.EndOfDay = parser.Clock{Hour: 17}
	}
	if c.DefaultTime == (parser.Clock{}) {
		c.DefaultTime = c.EndOfDay
	}
	if c.NextWeekTime == (parser.Clock{}) {
		c.NextWeekTime = c.EndOfDay
	}
	if c.NextWeekDay == time.Sunday {
		c.NextWeekDay = time.Monday // the zero value; promise.Options reads it the same way
	}
	return c
}

// Extract reads a meeting that started at start. A cancelled ctx is
// returned (the job retries later); AI that is missing, switched off or
// failing on every window falls back to the rules.
func (x *Extractor) Extract(ctx context.Context, start time.Time, lines []Line) (Outcomes, error) {
	if len(lines) == 0 {
		return Outcomes{}, nil
	}
	if x.AI != nil {
		o, err := x.fromAI(ctx, start, lines)
		switch {
		case err == nil:
			return o, nil
		case ctx.Err() != nil:
			return Outcomes{}, ctx.Err()
		case errors.Is(err, ai.ErrUnavailable):
		default:
			// The engine failed on every part (slow to start, crashed): the
			// queue retries, and only after several tries takes the rules.
			return Outcomes{}, fmt.Errorf("%w: %w", ErrOutcomesFailed, err)
		}
	}
	return x.fromRules(lines), nil
}

// ErrOutcomesFailed means the local AI failed on every part of a meeting;
// trying again later may work.
var ErrOutcomesFailed = errors.New("local AI could not read the meeting")

// Rules is the outcomes from the promise rules alone (the queue's last
// resort after repeated AI failures).
func (x *Extractor) Rules(lines []Line) Outcomes { return x.fromRules(lines) }

func (x *Extractor) fromAI(ctx context.Context, start time.Time, lines []Line) (Outcomes, error) {
	words := x.Words
	if words <= 0 {
		words = ai.MaxMeetingWindowWords
	}
	wins := Windows(lines, words)
	var (
		o      Outcomes
		points []string
		ok     int
		last   error
	)
	seenMine, seenOthers, seenDec := map[string]bool{}, map[string]bool{}, map[string]bool{}
	cfg := x.times()
	for i, w := range wins {
		n, err := x.AI.MeetingWindow(ctx, Script(w))
		if x.OnWindow != nil {
			x.OnWindow(i+1, len(wins))
		}
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, ai.ErrUnavailable) {
				return Outcomes{}, err
			}
			log.Printf("meeting: notes for part %d of %d failed: %v", i+1, len(wins), err)
			last = err
			continue
		}
		ok++
		points = append(points, n.SummaryPoints...)
		for _, a := range n.MyActions {
			if k := key(a.What); k != "" && !seenMine[k] && len(o.Mine) < maxMine {
				seenMine[k] = true
				o.Mine = append(o.Mine, Action{What: sentenceCase(a.What), WhenPhrase: a.DuePhrase, Due: resolveDue(a.DuePhrase, w[0].At, cfg)})
			}
		}
		for _, a := range n.OthersActions {
			if k := key(a.What); k != "" && !seenOthers[k] && len(o.Others) < maxOthers {
				seenOthers[k] = true
				o.Others = append(o.Others, OtherAction{Who: a.WhoHint, What: sentenceCase(a.What)})
			}
		}
		for _, d := range n.Decisions {
			if k := key(d); k != "" && !seenDec[k] && len(o.Decisions) < maxDecisions {
				seenDec[k] = true
				o.Decisions = append(o.Decisions, d)
			}
		}
	}
	if ok == 0 {
		if last == nil {
			last = errors.New("no notes")
		}
		return Outcomes{}, last
	}
	o.Summary = points
	if len(wins) > 1 || len(points) > maxSummary {
		if merged, err := x.AI.MeetingSummary(ctx, points); err == nil {
			o.Summary = merged
		} else if ctx.Err() != nil {
			return Outcomes{}, ctx.Err()
		} else {
			log.Printf("meeting: summary merge failed, keeping the first points: %v", err)
		}
	}
	if len(o.Summary) > maxSummary {
		o.Summary = o.Summary[:maxSummary]
	}
	log.Printf("meeting: outcomes from %d of %d part(s): %d summary point(s), %d mine, %d others', %d decision(s)",
		ok, len(wins), len(o.Summary), len(o.Mine), len(o.Others), len(o.Decisions))
	return o, nil
}

// fromRules runs the promise rules on each line the user said; only
// candidates with a time phrase count (rules alone are too noisy without
// one, as in promise.Detect).
func (x *Extractor) fromRules(lines []Line) Outcomes {
	cfg := x.times()
	opt := promise.Options{Loc: cfg.Loc, EndOfDay: cfg.EndOfDay, NextWeekDay: cfg.NextWeekDay}
	o := Outcomes{FromRules: true}
	seen := map[string]bool{}
	for _, l := range lines {
		if l.Who != WhoMe {
			continue
		}
		for _, c := range promise.Find(l.Text, l.At, opt) {
			k := key(c.What)
			if c.WhenPhrase == "" || k == "" || seen[k] || len(o.Mine) == maxMine {
				continue
			}
			seen[k] = true
			due := c.Due
			o.Mine = append(o.Mine, Action{What: sentenceCase(c.What), WhenPhrase: c.WhenPhrase, Due: &due})
		}
	}
	return o
}

// Windows cuts the script into runs of whole lines of at most words words
// (a single longer line is a window of its own).
func Windows(lines []Line, words int) [][]Line {
	var out [][]Line
	var cur []Line
	n := 0
	for _, l := range lines {
		w := ai.LineWords(l.Text) // words plus the time and speaker
		if n+w > words && len(cur) > 0 {
			out = append(out, cur)
			cur, n = nil, 0
		}
		cur = append(cur, l)
		n += w
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// Script is lines as the model reads them: "[11:32] Me: …".
func Script(lines []Line) string {
	var b strings.Builder
	for _, l := range lines {
		fmt.Fprintf(&b, "[%s] %s: %s\n", l.At.Format("15:04"), l.Who, strings.Join(strings.Fields(l.Text), " "))
	}
	return b.String()
}

// resolveDue turns a due phrase said in a meeting that started at start
// into a time: a date without a time of day lands at the end of that day.
// nil when there is no phrase or the parser cannot read it.
func resolveDue(phrase string, start time.Time, cfg parser.Config) *time.Time {
	if strings.TrimSpace(phrase) == "" {
		return nil
	}
	w, ok := parser.FindWhen(phrase, start, cfg)
	if !ok {
		return nil
	}
	due := w.Due
	if !w.HasTime {
		d := w.Due.In(cfg.Loc)
		eod := time.Date(d.Year(), d.Month(), d.Day(), cfg.EndOfDay.Hour, cfg.EndOfDay.Minute, 0, 0, cfg.Loc)
		if !eod.Before(start) {
			due = eod.UTC()
		}
	}
	return &due
}

// key is s for de-duplication: lowercase letters and digits only.
func key(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

func sentenceCase(s string) string {
	s = strings.TrimSpace(s)
	for i, r := range s {
		return string(unicode.ToUpper(r)) + s[i+len(string(r)):]
	}
	return s
}

// OutcomesMarkdown is the outcomes as the meeting task's description shows
// them, ahead of the transcript line; "" when there is nothing.
func OutcomesMarkdown(o Outcomes, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	var parts []string
	list := func(head string, items []string) {
		if len(items) > 0 {
			parts = append(parts, "**"+head+"**\n\n"+strings.Join(items, "\n"))
		}
	}
	var sum, mine, others, dec []string
	for _, s := range o.Summary {
		sum = append(sum, "- "+mdText(s))
	}
	for _, a := range o.Mine {
		l := "- [ ] " + mdText(a.What)
		if a.WhenPhrase != "" {
			l += " — " + mdText(a.WhenPhrase)
			if a.Due != nil {
				l += " (" + a.Due.In(loc).Format("Mon 2 Jan") + ")"
			}
		}
		if a.TaskID != "" {
			l += " ([task](item:" + a.TaskID + "))"
		}
		mine = append(mine, l)
	}
	for _, a := range o.Others {
		if a.Who != "" {
			others = append(others, "- "+mdText(a.Who)+": "+mdText(a.What))
		} else {
			others = append(others, "- "+mdText(a.What))
		}
	}
	for _, d := range o.Decisions {
		dec = append(dec, "- "+mdText(d))
	}
	list("Summary", sum)
	if o.FromRules {
		list("My action items (from what you said)", mine)
	} else {
		list("My action items", mine)
	}
	list("Others' action items", others)
	list("Decisions", dec)
	return strings.Join(parts, "\n\n")
}

// mdSpecial escapes the Markdown punctuation that would turn model or
// transcript text into links, checkboxes, emphasis or HTML.
var mdSpecial = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`, "*", `\*`, "_", `\_`, "`", "\\`",
	"<", `\<`, ">", `\>`, "~", `\~`, "|", `\|`)

// mdText is s as plain text inside a Markdown list item: one line, with
// its punctuation escaped and no heading, list or quote at its start.
func mdText(s string) string {
	s = mdSpecial.Replace(strings.Join(strings.Fields(s), " "))
	if s != "" && strings.ContainsRune("#-+", rune(s[0])) {
		s = `\` + s
	}
	return s
}
