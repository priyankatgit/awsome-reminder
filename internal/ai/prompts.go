package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"
)

// PromptVersion changes whenever a prompt or schema below changes, so a
// measurement in the plan can be matched to the prompts it used.
const PromptVersion = 1

// ErrUnavailable means local AI is not installed, or its switch for this
// use is off; callers fall back (promise rules) or hide the feature.
var ErrUnavailable = errors.New("ai: local AI is not available")

// Limits on what goes in and comes out.
const (
	MaxCandidates   = 5
	MaxWhatWords    = 12
	MaxSummaryWords = 120
	maxEmailChars   = 6000
	maxLineChars    = 200
	maxDayLines     = 60
	maxBulletWords  = 25
)

// EmptyDay is the summary of a day with nothing on it (no model run).
const EmptyDay = "Nothing on your day yet."

// Verdict is the model's check of a promise candidate.
type Verdict struct {
	IsPromise  bool   `json:"is_promise"`
	What       string `json:"what"`        // imperative, at most 12 words
	WhenPhrase string `json:"when_phrase"` // verbatim time words, "" if none
}

const confirmSystem = `You check sentences from an email that the user wrote and sent.
Decide whether the user promised to do something later for the recipient: send, share, check, look into, update, confirm, follow up or get back to them.
These are NOT promises: questions; requests or instructions to the recipient; offers that depend on a condition ("if you need anything, I can..."); polite closings such as "let me know", "happy to help", "will do", "will keep you posted"; things already done ("I have sent", "please find attached"); and promises made by someone else.
Reply in JSON:
- is_promise: true or false;
- what: the promised action as a short command of at most 12 words, such as "send the access details" (empty when not a promise);
- when_phrase: the time words exactly as written, such as "by EOD", "tomorrow", "next week" (empty when there are none).`

var confirmSchema = json.RawMessage(`{"type":"object","properties":{` +
	`"is_promise":{"type":"boolean"},` +
	`"what":{"type":"string","maxLength":120},` +
	`"when_phrase":{"type":"string","maxLength":60}},` +
	`"required":["is_promise","what","when_phrase"],"additionalProperties":false}`)

const deliversSystem = `The user promised someone to do something. Below is a later email the user sent to the same person.
Decide whether this email delivers what was promised (it sends, answers or completes it). Reply in JSON: delivers: true or false.`

var deliversSchema = json.RawMessage(`{"type":"object","properties":{"delivers":{"type":"boolean"}},"required":["delivers"],"additionalProperties":false}`)

const daySystem = `You write a short brief of the user's day from the list you are given.
Use only the facts in the list. Never add names, times, places, meetings or tasks that are not in it, and never guess what a meeting is about.
Write 3 to 5 plain sentences, at most 120 words in all, speaking to the user ("You have..."). Cover the meetings and the busiest stretch, what is overdue or due today, the promises due, and who is waiting on a reply.
No greeting, no list, no headings, no markdown.`

const emailSystem = `Summarize the email below for the user in 2 to 4 short bullet points: what the sender wants, what the user promised, and any deadline or date.
Use only what the email says; never add facts. Each bullet is one short sentence of at most 20 words.
Reply in JSON: bullets: the list of bullet texts, without bullet marks.`

var emailSchema = json.RawMessage(`{"type":"object","properties":{"bullets":{"type":"array","items":{"type":"string","maxLength":200},"minItems":1,"maxItems":4}},"required":["bullets"],"additionalProperties":false}`)

// chat runs one request when AI is ready and allowed(switches) holds.
func (m *Manager) chat(ctx context.Context, what string, allowed func(settingsFile) bool, r ChatRequest) (string, error) {
	m.mu.Lock()
	ok := allowed(m.cfg)
	m.mu.Unlock()
	if !ok {
		return "", ErrUnavailable
	}
	e, err := m.engine()
	if err != nil {
		return "", err
	}
	start := time.Now()
	out, err := e.Chat(ctx, r)
	if err != nil {
		// The error never carries the prompt or the reply.
		log.Printf("ai: %s failed after %v: %v", what, time.Since(start).Round(time.Millisecond), err)
		return "", err
	}
	log.Printf("ai: %s in %v", what, time.Since(start).Round(time.Millisecond))
	return out, nil
}

func checksPromises(f settingsFile) bool { return f.CheckPromises }
func summarizes(f settingsFile) bool     { return f.Summaries }

// Confirm asks the model whether the candidate sentences of one sent email
// (at most MaxCandidates are used) make a promise. It implements the promise
// rules' Confirmer. ErrUnavailable when AI is not installed or "Use AI to
// check promises" is off.
func (m *Manager) Confirm(ctx context.Context, subject string, candidates []string) (Verdict, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "Subject: %s\nSentences:\n", oneLine(subject, maxLineChars))
	n := 0
	for _, c := range candidates {
		if c = oneLine(c, 400); c == "" {
			continue
		}
		if n == MaxCandidates {
			break
		}
		n++
		fmt.Fprintf(&b, "%d. %s\n", n, c)
	}
	if n == 0 {
		return Verdict{}, nil
	}
	out, err := m.chat(ctx, "promise check", checksPromises, ChatRequest{System: confirmSystem, User: b.String(), Schema: confirmSchema, MaxTokens: 80})
	if err != nil {
		return Verdict{}, err
	}
	var v Verdict
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return Verdict{}, errors.New("ai: the model's promise check was not valid JSON")
	}
	v.What = capWords(oneLine(v.What, 200), MaxWhatWords)
	v.WhenPhrase = oneLine(v.WhenPhrase, 60)
	if !v.IsPromise {
		v.What, v.WhenPhrase = "", ""
	}
	return v, nil
}

// Delivers asks whether a later email to the same person delivers what was
// promised ("send the access details").
func (m *Manager) Delivers(ctx context.Context, what, email string) (bool, error) {
	user := "Promised: " + oneLine(what, maxLineChars) + "\n\nLater email:\n" + clip(email, maxEmailChars/2)
	out, err := m.chat(ctx, "delivery check", checksPromises, ChatRequest{System: deliversSystem, User: user, Schema: deliversSchema, MaxTokens: 20})
	if err != nil {
		return false, err
	}
	var v struct {
		Delivers bool `json:"delivers"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return false, errors.New("ai: the model's delivery check was not valid JSON")
	}
	return v.Delivers, nil
}

// SummarizeDay writes a brief of the day from compact lines ("09:30-09:45
// meeting: Standup", "due 17:30: Send the access details (promise)"): plain
// text, at most MaxSummaryWords words. No lines: EmptyDay, without the model.
func (m *Manager) SummarizeDay(ctx context.Context, lines []string) (string, error) {
	var b strings.Builder
	b.WriteString("My day:\n")
	n := 0
	for _, l := range lines {
		if l = oneLine(l, maxLineChars); l == "" || n == maxDayLines {
			continue
		}
		n++
		b.WriteString("- " + l + "\n")
	}
	if n == 0 {
		m.mu.Lock()
		ok := m.cfg.Summaries
		m.mu.Unlock()
		if !ok {
			return "", ErrUnavailable
		}
		return EmptyDay, nil
	}
	out, err := m.chat(ctx, "day summary", summarizes, ChatRequest{System: daySystem, User: b.String(), MaxTokens: 260})
	if err != nil {
		return "", err
	}
	s := capSummary(plainText(out), MaxSummaryWords)
	if s == "" {
		return "", errors.New("ai: the model wrote an empty summary")
	}
	return s, nil
}

// SummarizeEmail returns 2–4 bullets for one email's text.
func (m *Manager) SummarizeEmail(ctx context.Context, text string) ([]string, error) {
	text = clip(text, maxEmailChars)
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("ai: there is no email text to summarize")
	}
	out, err := m.chat(ctx, "email summary", summarizes, ChatRequest{System: emailSystem, User: text, Schema: emailSchema, MaxTokens: 260})
	if err != nil {
		return nil, err
	}
	var v struct {
		Bullets []string `json:"bullets"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return nil, errors.New("ai: the model's email summary was not valid JSON")
	}
	var bullets []string
	for _, b := range v.Bullets {
		b = strings.TrimLeft(plainText(b), "-•*· ")
		if b = capWords(b, maxBulletWords); b != "" && len(bullets) < 4 {
			bullets = append(bullets, b)
		}
	}
	if len(bullets) == 0 {
		return nil, errors.New("ai: the model wrote an empty summary")
	}
	return bullets, nil
}

// oneLine collapses whitespace and cuts s to at most max runes.
func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = strings.TrimSpace(string(r[:max]))
	}
	return s
}

// clip cuts s to at most max runes, keeping line breaks.
func clip(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max])
	}
	return s
}

// plainText drops markdown marks and collapses whitespace.
func plainText(s string) string {
	s = strings.NewReplacer("**", "", "__", "", "`", "", "#", "").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

// capWords keeps at most n words, dropping a trailing comma or semicolon.
func capWords(s string, n int) string {
	w := strings.Fields(s)
	if len(w) <= n {
		return strings.Join(w, " ")
	}
	return strings.TrimRight(strings.Join(w[:n], " "), ",;:")
}

// capSummary keeps at most n words; a longer text is cut back to its last
// whole sentence within the limit, or ends with "…" when there is none.
func capSummary(s string, n int) string {
	w := strings.Fields(s)
	if len(w) <= n {
		return s
	}
	cut := strings.Join(w[:n], " ")
	if i := strings.LastIndexAny(cut, ".!?"); i > 0 && i >= len(cut)/2 {
		return cut[:i+1]
	}
	return strings.TrimRightFunc(cut, func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSpace(r) }) + "…"
}
