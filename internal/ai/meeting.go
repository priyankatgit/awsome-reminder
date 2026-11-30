package ai

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// Meeting notes (internal/meeting): the transcript of a meeting is read in
// windows of about 1,800 words, each giving MeetingNotes; a final pass
// merges the summary points of all windows.

// MaxMeetingWindowWords is the size of one window of script, counted with
// LineWords (words plus each line's time and speaker). Measured on the
// test script at about 1.4 tokens per counted word: about 1,850 tokens,
// which leaves the 4,096-token context room for the prompt (about 400) and
// the reply (meetingReplyTokens).
const MaxMeetingWindowWords = 1300

// meetingReplyTokens bounds one window's reply; the schema's caps keep a
// full reply under it.
const meetingReplyTokens = 1000

// LineWords is how much one script line counts towards a window: its words
// plus 6 for "[11:32] Others:" (the time alone is several tokens).
func LineWords(line string) int { return len(strings.Fields(line)) + 6 }

// MeetingAction is something the user ("Me") committed to.
type MeetingAction struct {
	What      string `json:"what"`       // a short command: "send the deck to the team"
	DuePhrase string `json:"due_phrase"` // the time words as said ("by Friday"), or ""
}

// OthersAction is something another attendee committed to.
type OthersAction struct {
	WhoHint string `json:"who_hint"` // a name if one was said, else ""
	What    string `json:"what"`
}

// MeetingNotes is what one window of a meeting yields.
type MeetingNotes struct {
	SummaryPoints []string        `json:"summary_points"`
	MyActions     []MeetingAction `json:"my_actions"`
	OthersActions []OthersAction  `json:"others_actions"`
	Decisions     []string        `json:"decisions"`
}

const meetingSystem = `You read part of a meeting transcript. Each line is "[time] Speaker: words". "Me" is the user; "Others" is everyone else on the call.
Write notes in JSON with:
- summary_points: 2 to 5 short points on what was discussed, one sentence each.
- my_actions: what Me committed to do ("I'll send it", "let me check"), or a request to Me that Me accepted ("can you…" then "sure"). Never a task someone else took, never something only mentioned, never small talk, never something done right away during the call (sharing the screen, muting, looking at something now). what: a short command of at most 12 words ("send the deck to the team"); due_phrase: the time words exactly as said ("by Friday", "tomorrow"), or empty.
- others_actions: what Others committed to do. who_hint: a person's name only if a name was said, else empty (never "Others" or "Me"); what: a short command.
- decisions: only what the meeting explicitly agreed or decided ("let's go with…", "it's decided", "we agreed"), one sentence each. Usually none or one or two. Never a status update, a summary point or a task.
Use only what the transcript says. Empty lists are fine. Never invent names, dates or tasks.`

var meetingSchema = json.RawMessage(`{"type":"object","properties":{` +
	`"summary_points":{"type":"array","items":{"type":"string","maxLength":160},"maxItems":5},` +
	`"my_actions":{"type":"array","items":{"type":"object","properties":{"what":{"type":"string","maxLength":100},"due_phrase":{"type":"string","maxLength":40}},"required":["what","due_phrase"],"additionalProperties":false},"maxItems":6},` +
	`"others_actions":{"type":"array","items":{"type":"object","properties":{"who_hint":{"type":"string","maxLength":30},"what":{"type":"string","maxLength":100}},"required":["who_hint","what"],"additionalProperties":false},"maxItems":6},` +
	`"decisions":{"type":"array","items":{"type":"string","maxLength":160},"maxItems":4}},` +
	`"required":["summary_points","my_actions","others_actions","decisions"],"additionalProperties":false}`)

const meetingMergeSystem = `Below are notes taken from the parts of one meeting, in order. Write the meeting's summary as 5 to 8 short bullet points of one sentence each, most important first.
Use only what the notes say; merge repeats; never add facts.
Reply in JSON: bullets: the list of bullet texts, without bullet marks.`

var meetingMergeSchema = json.RawMessage(`{"type":"object","properties":{"bullets":{"type":"array","items":{"type":"string","maxLength":200},"minItems":1,"maxItems":8}},"required":["bullets"],"additionalProperties":false}`)

// Caps on what one window's notes keep.
const (
	maxPointWords = 30
	maxMergeIn    = 60 // summary points sent to the merge
)

// MeetingWindow reads one window of a meeting script ("[11:32] Me: …" lines,
// at most MaxMeetingWindowWords words; more is cut) into notes. It uses the
// "Summaries" switch: ErrUnavailable when AI is not set up or it is off.
func (m *Manager) MeetingWindow(ctx context.Context, script string) (MeetingNotes, error) {
	script = capWordsKeepLines(script, MaxMeetingWindowWords)
	if strings.TrimSpace(script) == "" {
		return MeetingNotes{}, errors.New("ai: there is no transcript to read")
	}
	out, err := m.chat(ctx, "meeting notes", summarizes, ChatRequest{System: meetingSystem, User: script, Schema: meetingSchema, MaxTokens: meetingReplyTokens})
	if err != nil {
		return MeetingNotes{}, err
	}
	var n MeetingNotes
	if err := json.Unmarshal([]byte(out), &n); err != nil {
		return MeetingNotes{}, errors.New("ai: the model's meeting notes were not valid JSON")
	}
	clean := func(list []string, words int) []string {
		var out []string
		for _, s := range list {
			if s = capWords(strings.TrimLeft(plainText(s), "-•*· "), words); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	res := MeetingNotes{
		SummaryPoints: clean(n.SummaryPoints, maxPointWords),
		Decisions:     clean(n.Decisions, maxPointWords),
	}
	for _, a := range n.MyActions {
		if w := capWords(plainText(a.What), MaxWhatWords); w != "" && !isInCall(w) {
			res.MyActions = append(res.MyActions, MeetingAction{What: w, DuePhrase: oneLine(a.DuePhrase, 60)})
		}
	}
	for _, a := range n.OthersActions {
		if w := capWords(plainText(a.What), MaxWhatWords); w != "" {
			who := oneLine(a.WhoHint, 40)
			if l := strings.ToLower(who); l == "others" || l == "me" || l == "someone" || l == "unknown" {
				who = "" // the speaker label, not a name
			}
			res.OthersActions = append(res.OthersActions, OthersAction{WhoHint: who, What: w})
		}
	}
	return res, nil
}

// MeetingSummary merges the summary points of a meeting's windows into 5–8
// bullets.
func (m *Manager) MeetingSummary(ctx context.Context, points []string) ([]string, error) {
	var b strings.Builder
	n := 0
	for _, p := range points {
		if p = oneLine(p, maxLineChars); p == "" || n == maxMergeIn {
			continue
		}
		n++
		b.WriteString("- " + p + "\n")
	}
	if n == 0 {
		return nil, errors.New("ai: there are no notes to merge")
	}
	out, err := m.chat(ctx, "meeting summary", summarizes, ChatRequest{System: meetingMergeSystem, User: b.String(), Schema: meetingMergeSchema, MaxTokens: 400})
	if err != nil {
		return nil, err
	}
	var v struct {
		Bullets []string `json:"bullets"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return nil, errors.New("ai: the model's meeting summary was not valid JSON")
	}
	var bullets []string
	for _, s := range v.Bullets {
		if s = capWords(strings.TrimLeft(plainText(s), "-•*· "), maxPointWords); s != "" && len(bullets) < 8 {
			bullets = append(bullets, s)
		}
	}
	if len(bullets) == 0 {
		return nil, errors.New("ai: the model wrote an empty summary")
	}
	return bullets, nil
}

// capWordsKeepLines keeps whole lines while the word count stays within n.
func capWordsKeepLines(s string, n int) string {
	var keep []string
	words := 0
	for _, l := range strings.Split(s, "\n") {
		w := 0
		if strings.TrimSpace(l) != "" {
			w = LineWords(l) - 3 // the time and speaker are already among its words
		}
		if words+w > n && len(keep) > 0 {
			break
		}
		keep = append(keep, l)
		words += w
	}
	return strings.Join(keep, "\n")
}

// inCall matches actions done during the call itself, which small models
// sometimes list as commitments despite the prompt.
var inCall = regexp.MustCompile(`(?i)\b(share|sharing|present|presenting)\b.*\bscreen\b|\b(un)?mute\b|\bscreen ?share\b|\bjoin the call\b|\bdrop off\b`)

// isInCall reports an action that only happens during the call.
func isInCall(what string) bool { return inCall.MatchString(what) }
