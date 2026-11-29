// Package promise finds the promises the user made in their own sent email
// ("I'll get back to you by EOD", "will send the details next week") and
// resolves each one's due date. It is pure: no Outlook and no AI. A Confirmer
// (the local model) may check the rule pass's candidates, but is optional.
package promise

import (
	"context"
	"fmt"
	"strings"
	"time"

	"awesome-reminder/internal/parser"
)

// Candidate is a sentence the rule pass takes for a promise.
type Candidate struct {
	// Sentence is the sentence as written.
	Sentence string
	// What is a best-effort imperative ("send them the access details"),
	// which the model may replace.
	What string
	// WhenPhrase is the time phrase as written ("by EOD", "next week"), or
	// "" when none was said.
	WhenPhrase string
	// Due is when the promise is due, in UTC.
	Due time.Time
	// HasTime reports whether the phrase fixed a time of day ("by 3pm",
	// "EOD"). When false, Due is at the end of the working day.
	HasTime bool
}

// Options are the user's settings the engine depends on. The zero value
// works: SentOn's location, a 17:00 end of day, Monday to Friday, 2 working
// days when no time is said, and Monday as "next week".
type Options struct {
	Loc                *time.Location // nil: SentOn's location
	EndOfDay           parser.Clock   // zero: 17:00
	WorkDays           []time.Weekday // empty: Monday to Friday
	DefaultWorkingDays int            // <= 0: 2
	// NextWeekDay is the day "next week" means. Sunday, the zero value, is
	// read as Monday.
	NextWeekDay time.Weekday
}

func (o Options) withDefaults(sentOn time.Time) Options {
	if o.Loc == nil {
		o.Loc = sentOn.Location()
	}
	if o.EndOfDay == (parser.Clock{}) {
		o.EndOfDay = parser.Clock{Hour: 17}
	}
	if len(o.WorkDays) == 0 {
		o.WorkDays = []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday}
	}
	if o.DefaultWorkingDays <= 0 {
		o.DefaultWorkingDays = 2
	}
	if o.NextWeekDay == time.Sunday {
		o.NextWeekDay = time.Monday
	}
	return o
}

// parserConfig makes a date said without a time land at end of day.
func (o Options) parserConfig() parser.Config {
	return parser.Config{Loc: o.Loc, DefaultTime: o.EndOfDay, NextWeekDay: o.NextWeekDay,
		NextWeekTime: o.EndOfDay, EndOfDay: o.EndOfDay}
}

// Find runs the rule pass on a plain-text sent body: it strips the quoted
// thread, splits sentences and returns each first-person commitment that is
// not a question, a conditional or polite filler, in the order written.
func Find(body string, sentOn time.Time, opt Options) []Candidate {
	opt = opt.withDefaults(sentOn)
	var out []Candidate
	seen := map[string]bool{}
	for _, raw := range Sentences(StripQuoted(body)) {
		c, ok := candidate(raw, sentOn, opt)
		if !ok || seen[c.Sentence] {
			continue
		}
		seen[c.Sentence] = true
		out = append(out, c)
	}
	return out
}

func candidate(raw string, sentOn time.Time, opt Options) (Candidate, bool) {
	s := prepare(normalize(raw))
	m, ok := commitment(s)
	if !ok {
		return Candidate{}, false
	}
	action := s.words[m.verb:]
	c := Candidate{Sentence: strings.TrimSpace(raw)}
	w, ok := parser.FindWhen(strings.Join(action, " "), sentOn, opt.parserConfig())
	if !ok {
		w, ok = parser.FindWhen(strings.Join(s.words[:m.start], " "), sentOn, opt.parserConfig())
	}
	if ok {
		c.WhenPhrase = w.Phrase
		c.Due, c.HasTime = dueFrom(w, sentOn, opt), w.HasTime
	} else {
		c.Due = defaultDue(sentOn, opt)
	}
	c.What = what(action, m.gerund, c.WhenPhrase)
	return c, true
}

// dueFrom moves a date said without a time to end of day on that date. If
// that is already past at SentOn ("today", said after end of day), the
// parser's time is kept.
func dueFrom(w parser.When, sentOn time.Time, opt Options) time.Time {
	if w.HasTime {
		return w.Due
	}
	d := w.Due.In(opt.Loc)
	eod := time.Date(d.Year(), d.Month(), d.Day(), opt.EndOfDay.Hour, opt.EndOfDay.Minute, 0, 0, opt.Loc)
	if eod.Before(sentOn) {
		return w.Due
	}
	return eod.UTC()
}

// defaultDue is SentOn plus the default number of working days, at end of day.
func defaultDue(sentOn time.Time, opt Options) time.Time {
	work := map[time.Weekday]bool{}
	for _, d := range opt.WorkDays {
		work[d] = true
	}
	y, mo, day := sentOn.In(opt.Loc).Date()
	d := time.Date(y, mo, day, 12, 0, 0, 0, opt.Loc) // noon: safe across DST
	for n, guard := 0, 0; n < opt.DefaultWorkingDays && guard < 3700; guard++ {
		d = d.AddDate(0, 0, 1)
		if work[d.Weekday()] {
			n++
		}
	}
	y, mo, day = d.Date()
	return time.Date(y, mo, day, opt.EndOfDay.Hour, opt.EndOfDay.Minute, 0, 0, opt.Loc).UTC()
}

// Pick returns the candidate an email's single promise item is made from:
// the earliest due, the first written on a tie.
func Pick(cands []Candidate) (Candidate, bool) {
	if len(cands) == 0 {
		return Candidate{}, false
	}
	best := cands[0]
	for _, c := range cands[1:] {
		if c.Due.Before(best.Due) {
			best = c
		}
	}
	return best, true
}

// Verdict is the model's answer for one candidate sentence.
type Verdict struct {
	IsPromise bool
	// What replaces the rule pass's What when not empty (at most 12 words,
	// imperative).
	What string
	// ToWhom is a hint at who the promise was made to; the engine ignores it.
	ToWhom string
	// WhenPhrase is the time phrase verbatim, or "". When the parser
	// resolves it, it replaces the rule pass's phrase.
	WhenPhrase string
}

// Confirmer checks candidate sentences, one Verdict per sentence in order.
// The local AI engine implements it.
type Confirmer interface {
	Confirm(ctx context.Context, subject string, sentences []string) ([]Verdict, error)
}

// MaxConfirm is the most candidate sentences sent to a Confirmer per email.
const MaxConfirm = 5

// Detect returns the promises in one sent email. Without a Confirmer only
// candidates with a time phrase are kept (rules alone need one). With a
// Confirmer, the first MaxConfirm candidates are sent to it and those it
// confirms are kept, with its What and time phrase. If the Confirmer fails
// or answers with the wrong number of verdicts, Detect returns the
// rules-only result together with the error, so the caller can log it and
// carry on.
func Detect(ctx context.Context, conf Confirmer, subject, body string, sentOn time.Time, opt Options) ([]Candidate, error) {
	cands := Find(body, sentOn, opt)
	if conf == nil || len(cands) == 0 {
		return timed(cands), nil
	}
	ask := cands
	if len(ask) > MaxConfirm {
		ask = ask[:MaxConfirm]
	}
	sentences := make([]string, len(ask))
	for i, c := range ask {
		sentences[i] = c.Sentence
	}
	verdicts, err := conf.Confirm(ctx, subject, sentences)
	if err == nil && len(verdicts) != len(ask) {
		err = fmt.Errorf("promise: confirmer gave %d verdicts for %d sentences", len(verdicts), len(ask))
	}
	if err != nil {
		return timed(cands), err
	}
	opt = opt.withDefaults(sentOn)
	var out []Candidate
	for i, v := range verdicts {
		if !v.IsPromise {
			continue
		}
		c := ask[i]
		if w := strings.TrimSpace(v.What); w != "" {
			c.What = w
		}
		if p := strings.TrimSpace(v.WhenPhrase); p != "" {
			if w, ok := parser.FindWhen(p, sentOn, opt.parserConfig()); ok {
				c.WhenPhrase, c.Due, c.HasTime = w.Phrase, dueFrom(w, sentOn, opt), w.HasTime
			}
		}
		out = append(out, c)
	}
	return out, nil
}

func timed(cands []Candidate) []Candidate {
	var out []Candidate
	for _, c := range cands {
		if c.WhenPhrase != "" {
			out = append(out, c)
		}
	}
	return out
}
