package parser

import (
	"strings"
	"time"
)

// When is a time phrase found in free text by FindWhen.
type When struct {
	// Phrase is the matched words as written, including a leading
	// "by", "on", "at" or "for", without surrounding punctuation.
	Phrase string
	// Due is the resolved time, in UTC.
	Due time.Time
	// HasTime reports whether the phrase fixed a time of day: a clock, an
	// end-of-day word (EOD, COB), "tonight" or a minutes/hours offset. When
	// false the clock in Due is the config default and callers may replace it.
	HasTime bool
}

// edgePunct is trimmed from both ends of each word before matching, so
// "by Friday." and "(next week)" are found in sentences.
const edgePunct = `.,;:!?()[]"'`

// FindWhen finds the first time phrase in free text (a sentence, not
// quick-capture input) and resolves it against now. Unlike Parse it ignores
// punctuation around words, treats double quotes as ordinary text, and also
// knows the phrases people use when promising: "cob", "end of day", "by Fri",
// "early next week", "later this week", "this week", "end of the week",
// "eow", "in a couple of days" and "in a few days".
func FindWhen(text string, now time.Time, cfg Config) (When, bool) {
	fields := strings.Fields(text)
	toks := make([]token, len(fields))
	for i, f := range fields {
		toks[i] = token{Text: strings.Trim(f, edgePunct), prose: true}
	}
	p, ok := findPhrase(toks)
	if !ok {
		return When{}, false
	}
	start := phraseStart(toks, p)
	phraseText := strings.Trim(strings.Join(fields[start:p.start+p.n], " "), edgePunct)
	t, _ := resolvePhrase(p, now, cfg)
	hasTime := p.clock != nil || (p.date != nil && (p.date.kind == dkRelDur || p.date.kind == dkTonight))
	return When{Phrase: phraseText, Due: t.UTC(), HasTime: hasTime}, true
}
