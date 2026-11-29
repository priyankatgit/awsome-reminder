package promise

import (
	"regexp"
	"strings"
)

// maxWhatWords caps What, like the model's 12-word "what".
const maxWhatWords = 12

var (
	// clauseCutRe ends the promised action at a new clause.
	clauseCutRe = regexp.MustCompile(`(?i)(,\s*|\s+)(so|as|because|since|but|thanks|thank you|hope|please|once|while|which|meanwhile)\b.*$`)
	andWillRe   = regexp.MustCompile(`(?i)\band (i |we )?(will|shall|'ll) `)
	andIllRe    = regexp.MustCompile(`(?i)\band (i'll|we'll) `)
	// partOfDayRe is the "morning" left after "tomorrow" is removed.
	partOfDayRe = regexp.MustCompile(`(?i)^\s*(morning|afternoon|evening|night)\b`)
	trailingRe  = regexp.MustCompile(`(?i)(\s+(shortly|soon|asap|as soon as possible|at the earliest|as well|right away|then|too|again|accordingly|please|for them|and|or))+$`)
)

var pronouns = map[string]string{"you": "them", "your": "their", "yours": "theirs", "yourself": "themselves"}

// gerundBase turns the -ing forms people use after "I'll be" into the
// imperative.
var gerundBase = map[string]string{
	"sending": "send", "sharing": "share", "updating": "update", "checking": "check", "looking": "look",
	"getting": "get", "reviewing": "review", "preparing": "prepare", "working": "work", "following": "follow",
	"reaching": "reach", "circling": "circle", "confirming": "confirm", "fixing": "fix", "providing": "provide",
	"forwarding": "forward", "scheduling": "schedule", "setting": "set", "testing": "test", "deploying": "deploy",
	"drafting": "draft", "submitting": "submit", "calling": "call", "reverting": "revert",
	"investigating": "investigate", "arranging": "arrange", "completing": "complete", "finishing": "finish",
	"writing": "write", "running": "run", "doing": "do", "making": "make", "putting": "put", "pinging": "ping",
	"uploading": "upload", "creating": "create", "finalizing": "finalize", "finalising": "finalise",
}

// what builds a best-effort imperative ("send them the access details") from
// the words of the promised action, with the time phrase removed.
func what(action []string, gerund bool, phrase string) string {
	if len(action) == 0 {
		return ""
	}
	words := append([]string(nil), action...)
	if gerund {
		if base, ok := gerundBase[strings.ToLower(words[0])]; ok {
			words[0] = base
		}
	}
	text := strings.Join(words, " ")
	if phrase != "" {
		if i := strings.Index(text, phrase); i >= 0 {
			before := strings.TrimSuffix(strings.TrimRight(text[:i], " "), " first thing")
			after := partOfDayRe.ReplaceAllString(text[i+len(phrase):], "")
			text = before + " " + after
		}
	}
	text = strings.Join(strings.Fields(text), " ")
	text = clauseCutRe.ReplaceAllString(text, "")
	text = andWillRe.ReplaceAllString(text, "and ")
	text = andIllRe.ReplaceAllString(text, "and ")

	words = strings.Fields(text)
	for i, w := range words {
		core := strings.Trim(w, wordPunct)
		if p, ok := pronouns[strings.ToLower(core)]; ok {
			words[i] = strings.Replace(w, core, p, 1)
		}
	}
	if len(words) > maxWhatWords {
		words = words[:maxWhatWords]
	}
	text = strings.TrimRight(strings.Join(words, " "), wordPunct+" ")
	for {
		t := strings.TrimRight(trailingRe.ReplaceAllString(text, ""), wordPunct+" ")
		if t == text {
			break
		}
		text = t
	}
	return lowerFirst(text)
}

// lowerFirst lower-cases the first letter unless the first word is "I" or an
// acronym ("PO", "SOW").
func lowerFirst(s string) string {
	first, _, _ := strings.Cut(s, " ")
	if first == "" || first == "I" || first == "I'll" || (len(first) > 1 && strings.ToUpper(first) == first) {
		return s
	}
	if c := s[0]; c >= 'A' && c <= 'Z' {
		return string(c+'a'-'A') + s[1:]
	}
	return s
}
