package promise

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"awesome-reminder/internal/parser"
)

var (
	// greetingRe is a greeting line ("Hi Alex,", "Dear Mr. Roe,"); at most
	// maxGreetingWords words.
	greetingRe = regexp.MustCompile(`(?i)^(hi|hello|dear|hey)\b.*,$`)
	// goodMorningRe is "Good morning Ana," and the like; at most
	// maxGoodMorningWords words.
	goodMorningRe = regexp.MustCompile(`(?i)^good (morning|afternoon|evening)\b.*,$`)
	// nameGreetingRe is a name alone ("Ana,", "Alex Doe,"): 1 to 3
	// capitalised words and a comma.
	nameGreetingRe = regexp.MustCompile(`^\p{Lu}[\p{L}'’.\-]*(\s+\p{Lu}[\p{L}'’.\-]*){0,2},$`)
	// contactRe marks a contact line: an email address, mailto: or a URL.
	contactRe = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9\-]+(\.[a-z0-9\-]+)+|mailto:|https?://|\bwww\.`)
	// numberRe is a run of digits with the separators phone numbers use.
	numberRe = regexp.MustCompile(`[+(]?\d[\d\s().\-]*\d`)
	// dateRe is a date ("15-12-2026", "2026-12-15", "1.12.26"): not a phone.
	dateRe = regexp.MustCompile(`\d{1,4}[-./]\d{1,2}[-./]\d{2,4}`)
)

const (
	maxGreetingWords    = 5
	maxGoodMorningWords = 6
	// phoneDigits: a run of this many digits is a phone number.
	phoneDigits = 7
)

// signOffs end what the user wrote: the signature follows. Compared
// lower-cased, "&" read as "and", trailing punctuation removed.
var signOffs = set("thanks", "thank you", "thanks and regards", "regards", "best regards", "kind regards",
	"warm regards", "best", "cheers", "sincerely", "br", "thx", "many thanks", "thanks again", "thanks in advance",
	"best wishes")

// closingOnly are the sign-offs that never open an email: with a comma
// they start the signature even before any other text. "Thanks," and
// "Thank you," may open one ("Thanks,\nThe logs look clean…").
var closingOnly = set("regards", "best regards", "kind regards", "warm regards", "thanks and regards",
	"many thanks", "best wishes", "sincerely", "cheers", "br")

// signOff is the line as a sign-off key: lower-cased, "&" read as "and",
// trailing punctuation removed.
func signOff(line string) string {
	l := strings.ToLower(strings.ReplaceAll(line, "&", " and "))
	l = strings.Join(strings.Fields(l), " ")
	return strings.TrimRight(l, ".,;:!-– ")
}

func isSignOff(line string) bool { return signOffs[signOff(line)] }

// isGreeting reports a greeting line: "Hi Alex,", "Good morning team,", or a
// name alone ("Ana,").
func isGreeting(line string) bool {
	n := len(strings.Fields(line))
	return (greetingRe.MatchString(line) && n <= maxGreetingWords) ||
		(goodMorningRe.MatchString(line) && n <= maxGoodMorningWords) || nameGreetingRe.MatchString(line)
}

// isContact reports an email address, mailto:, a URL or a phone number: a
// run of at least phoneDigits digits in groups (spaces, dashes, dots or
// parentheses between them) with no letter glued to it. Dates and ticket
// numbers ("INC0012345") are not phone numbers.
func isContact(s string) bool {
	if contactRe.MatchString(s) {
		return true
	}
	s = dateRe.ReplaceAllString(s, " ")
	for _, m := range numberRe.FindAllStringIndex(s, -1) {
		if (m[0] > 0 && isLetter(s[m[0]-1])) || (m[1] < len(s) && isLetter(s[m[1]])) {
			continue
		}
		n := 0
		for _, r := range s[m[0]:m[1]] {
			if r >= '0' && r <= '9' {
				n++
			}
		}
		if n >= phoneDigits {
			return true
		}
	}
	return false
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// OwnSentences are the sentences the user wrote in a sent body, for the
// model to judge: the quoted thread, the greeting, the sign-off and the
// signature after it, contact lines and one-word sentences are left out.
// The rule pass's candidates come first, then the other sentences, each in
// written order, without duplicates, at most MaxConfirm.
//
// The signature starts at the first sign-off line ("Thanks,", "Best
// regards") that follows something the user wrote, or, before any text, a
// closing-only sign-off ending in a comma ("Many thanks," "Regards," then
// the name). "Thanks!", "Thanks," or "Thank you," before any text opens
// the email and is only dropped.
func OwnSentences(body string) []string {
	text := StripQuoted(body)
	var kept []string
	content := false
lines:
	for _, line := range strings.Split(normalizeNewlines(text), "\n") {
		l := strings.TrimSpace(line)
		switch {
		case l == "":
		case isSignOff(l):
			if content || (strings.HasSuffix(l, ",") && closingOnly[signOff(l)]) {
				break lines // the signature follows
			}
			continue
		case isGreeting(l):
			continue
		default:
			content = true
		}
		kept = append(kept, line)
	}
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if len(out) < MaxConfirm && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range candidateSentences(text) {
		add(s)
	}
	for _, s := range Sentences(strings.Join(kept, "\n")) {
		if len(strings.Fields(s)) < 2 || isContact(s) || isGreeting(s) {
			continue
		}
		add(s)
	}
	return out
}

// candidateSentences are the rule pass's candidate sentences in the user's
// text, in written order.
func candidateSentences(text string) []string {
	var out []string
	for _, raw := range Sentences(text) {
		if _, ok := commitment(prepare(normalize(raw))); ok {
			out = append(out, strings.TrimSpace(raw))
		}
	}
	return out
}

// Ask is a question or request the user wrote to the recipient: a reply the
// user now waits for.
type Ask struct{ Sentence, What string }

// DetectAll returns the promises in one sent email, judged by the model:
// every sentence OwnSentences gives goes to the Confirmer and those it
// confirms are kept. A sentence the rule pass also found keeps the rule's
// time and what unless the model gives a what or a time phrase the parser
// resolves; any other sentence is due at the model's time phrase or, without
// one, the default working days, with the model's what or the sentence
// itself (at most 12 words). On a Confirmer error it returns the error and no
// candidates: the caller retries later. Without a Confirmer it is Detect.
func DetectAll(ctx context.Context, conf Confirmer, subject, body string, sentOn time.Time, opt Options) ([]Candidate, error) {
	out, _, err := DetectAllAsks(ctx, conf, subject, body, sentOn, opt)
	return out, err
}

// DetectAllAsks is DetectAll that also returns the email's ask: the first
// sentence, in OwnSentences order, the model calls a question or request and
// that is not filler ("let me know"). At most one. Without a Confirmer there
// are no asks.
func DetectAllAsks(ctx context.Context, conf Confirmer, subject, body string, sentOn time.Time, opt Options) ([]Candidate, []Ask, error) {
	if conf == nil {
		out, err := Detect(ctx, nil, subject, body, sentOn, opt)
		return out, nil, err
	}
	sentences := OwnSentences(body)
	if len(sentences) == 0 {
		return nil, nil, nil
	}
	verdicts, err := conf.Confirm(ctx, subject, sentences)
	if err == nil && len(verdicts) != len(sentences) {
		err = fmt.Errorf("promise: confirmer gave %d verdicts for %d sentences", len(verdicts), len(sentences))
	}
	if err != nil {
		return nil, nil, err
	}
	opt = opt.withDefaults(sentOn)
	rules := map[string]Candidate{}
	for _, c := range Find(body, sentOn, opt) {
		rules[c.Sentence] = c
	}
	var out []Candidate
	var asks []Ask
	for i, v := range verdicts {
		if v.Ask && len(asks) == 0 && !fillerAsk(v.What, sentences[i]) {
			what := strings.TrimSpace(v.What)
			if what == "" {
				what = clipWords(sentences[i], maxWhatWords)
			}
			asks = append(asks, Ask{Sentence: sentences[i], What: what})
		}
		if !v.IsPromise {
			continue
		}
		c, ok := rules[sentences[i]]
		if !ok {
			c = Candidate{Sentence: sentences[i], What: clipWords(sentences[i], maxWhatWords), Due: defaultDue(sentOn, opt)}
		}
		out = append(out, confirmed(c, v, sentOn, opt))
	}
	return out, asks, nil
}

// confirmed applies the model's verdict to a candidate: its what, and its
// time phrase when the parser resolves it.
func confirmed(c Candidate, v Verdict, sentOn time.Time, opt Options) Candidate {
	if w := strings.TrimSpace(v.What); w != "" {
		c.What = w
	}
	if p := strings.TrimSpace(v.WhenPhrase); p != "" {
		if w, ok := parser.FindWhen(p, sentOn, opt.parserConfig()); ok {
			c.WhenPhrase, c.Due, c.HasTime = w.Phrase, dueFrom(w, sentOn, opt), w.HasTime
		}
	}
	return c
}

// clipWords is s cut to n words, without trailing punctuation.
func clipWords(s string, n int) string {
	words := strings.Fields(s)
	if len(words) > n {
		words = words[:n]
	}
	return strings.TrimRight(strings.Join(words, " "), wordPunct+" ")
}
