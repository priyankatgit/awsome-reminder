package promise

import (
	"regexp"
	"strings"
)

// sentence is one sentence prepared for the rule pass: its words as written
// and the same words lower-cased with surrounding punctuation removed.
type sentence struct {
	words []string
	lw    []string
	comma []bool // words[i] ends a clause (",", ";", ":" or a dash)
}

var (
	quoteRepl = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`, "–", "-", "—", "-")
	ampmRe    = regexp.MustCompile(`(?i)\b(\d{1,2}(?::\d{2})?)\s*([ap])\.m\.?`)
)

const wordPunct = `.,;:!?()[]"`

// normalize straightens quotes and dashes, writes "5 p.m." as "5pm" (which
// the parser knows) and collapses white space.
func normalize(s string) string {
	s = quoteRepl.Replace(s)
	s = ampmRe.ReplaceAllString(s, "${1}${2}m")
	return strings.Join(strings.Fields(s), " ")
}

func prepare(norm string) sentence {
	words := strings.Fields(norm)
	s := sentence{words: words, lw: make([]string, len(words)), comma: make([]bool, len(words))}
	for i, w := range words {
		s.lw[i] = strings.Trim(strings.ToLower(w), wordPunct+"'")
		switch {
		case w == "-":
			s.comma[i] = true
		case strings.HasSuffix(w, ","), strings.HasSuffix(w, ";"), strings.HasSuffix(w, ":"), strings.HasSuffix(w, "-"):
			s.comma[i] = true
		}
	}
	return s
}

func (s sentence) at(i int) string {
	if i < 0 || i >= len(s.lw) {
		return ""
	}
	return s.lw[i]
}

func set(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

var (
	// actionVerbs may follow a subject-less "will" ("Will send…") or "let me".
	actionVerbs = set("send", "share", "update", "check", "look", "confirm", "revert", "get", "circle",
		"follow", "review", "fix", "prepare", "arrange", "schedule", "call", "ping", "reply", "respond",
		"provide", "forward", "investigate", "do", "set", "test", "deploy", "raise", "create", "draft",
		"finalize", "finalise", "submit", "reach", "let", "work", "take", "have", "come", "loop", "keep",
		"deliver", "complete", "finish", "add", "ask", "discuss", "sync", "book", "dig", "push", "release",
		"resend", "upload", "email", "mail", "connect", "coordinate", "organise", "organize", "put", "write",
		"run", "start", "close", "resolve", "patch", "merge", "verify", "find", "double-check", "cross-check",
		"touch", "revisit", "escalate", "process", "try", "make", "be")
	// notCommitments follow "I will" without promising an action.
	notCommitments = set("need", "want", "wait", "require", "hope", "miss", "receive", "hear", "assume",
		"think", "like", "love", "see", "appreciate", "know", "would", "probably", "likely",
		// talking, meeting and choosing are not deliverables: "I'll talk to
		// you tomorrow", "I will join the call at 3pm", "we'll go with B".
		"leave", "talk", "speak", "chat", "meet", "join", "attend")
	// hedges right before the marker take the promise back: "Hope we will…".
	hedges = set("hope", "hopefully", "think", "guess", "maybe", "perhaps", "probably", "expect")
	// stateGerunds after "I'll be" describe where the user is, not a promise.
	stateGerunds = set("waiting", "needing", "hoping", "travelling", "traveling", "joining", "attending",
		"staying", "leaving", "flying", "going", "taking", "missing", "visiting")
	adverbs = set("definitely", "surely", "certainly", "also", "just", "quickly", "then", "now",
		"promptly", "personally", "gladly", "still", "first", "immediately", "again", "actually", "try")
	// clauseWords may stand right before a subject-less "will".
	clauseWords = set("and", "so", "then", "also", "ok", "okay", "sure", "thanks", "noted", "yes", "but",
		"hence", "meanwhile", "definitely", "absolutely", "great", "understood")
	// fillerTail is what may follow "will do" and still be filler.
	fillerTail  = set("", "thanks", "thank", "you", "again", "soon", "then", "sure", "ok", "okay", "for", "now", "so")
	reportVerbs = set("said", "mentioned", "promised", "told", "confirmed", "noted", "wrote", "informed",
		"stated", "assured", "says", "confirms", "mentions", "promises")
	// whetherVerbs make a following "if" mean "whether" ("check if").
	whetherVerbs = set("check", "see", "confirm", "know", "verify", "ask", "out", "wondering", "determine",
		"test", "figure", "look", "checking", "confirming")
	youWords = set("you", "your", "you've", "you're", "you'd")
)

// marker is a first-person future commitment found in a sentence: words
// [start, verb) are the marker ("I will", "let me", "Will"), words[verb:] the
// promised action.
type marker struct {
	start, verb int
	gerund      bool // "I'll be sharing": words[verb] is an -ing form
}

// commitment runs the rule pass on one sentence.
func commitment(s sentence) (marker, bool) {
	if isQuestion(s) || isConditional(s) {
		return marker{}, false
	}
	m, ok := findMarker(s)
	if !ok || reported(s, m.start) || hedges[s.at(m.start-1)] {
		return marker{}, false
	}
	return m, true
}

func isQuestion(s sentence) bool {
	for _, w := range s.words {
		if strings.Contains(w, "?") {
			return true
		}
	}
	return false
}

func isConditional(s sentence) bool {
	for i, w := range s.lw {
		switch w {
		case "if":
			if !whetherVerbs[s.at(i-1)] {
				return true
			}
		case "unless", "provided":
			return true
		case "case":
			if s.at(i-1) == "in" {
				return true
			}
		case "should":
			if youWords[s.at(i+1)] {
				return true
			}
		case "once", "when", "after", "until", "whenever":
			if youWords[s.at(i+1)] {
				return true
			}
		case "soon":
			if s.at(i-1) == "as" && s.at(i+1) == "as" && youWords[s.at(i+2)] {
				return true
			}
		}
	}
	return false
}

// reported reports someone else's words before the marker: "You mentioned
// you'll…", "Sam confirmed that we will…", "according to…".
func reported(s sentence, before int) bool {
	for j := 0; j < before; j++ {
		if s.lw[j] == "according" {
			return true
		}
		if reportVerbs[s.lw[j]] && j > 0 {
			switch s.lw[j-1] {
			case "i", "we", "as", "i've", "we've", "have", "had":
			default:
				return true
			}
		}
	}
	return false
}

func findMarker(s sentence) (marker, bool) {
	other := false // a "will" with someone else as the subject came earlier
	for i, w := range s.lw {
		n, needAction := 0, false
		switch {
		case w == "i'll" || w == "we'll":
			n = 1
		case (w == "i" || w == "we") && (s.at(i+1) == "will" || s.at(i+1) == "shall"):
			n = 2
		case (w == "i'm" || w == "we're") && s.at(i+1) == "going" && s.at(i+2) == "to":
			n = 3
		case (w == "i" && s.at(i+1) == "am" || w == "we" && s.at(i+1) == "are") && s.at(i+2) == "going" && s.at(i+3) == "to":
			n = 4
		// "lets me" is a common slip for "let me" in quick replies.
		case (w == "let" || w == "lets") && (s.at(i+1) == "me" || s.at(i+1) == "us"):
			n, needAction = 2, true
		case w == "will" || w == "shall":
			prev := s.at(i - 1)
			if prev == "i" || prev == "we" {
				continue // handled (and rejected) at the subject
			}
			if i > 0 && !s.comma[i-1] && !clauseWords[prev] {
				other = true // "Sam will…", "it will…"
				continue
			}
			if other && (prev == "and" || prev == "then") {
				continue // "Sam will check and will send…"
			}
			n, needAction = 1, true
		case strings.HasSuffix(w, "'ll"):
			other = true // "you'll", "they'll"
			continue
		}
		if n == 0 {
			continue
		}
		if m, ok := actionAfter(s, i, i+n, needAction); ok {
			return m, true
		}
	}
	return marker{}, false
}

// actionAfter checks the words after a marker at start (ending before v) and
// returns the marker when they promise an action.
func actionAfter(s sentence, start, v int, needAction bool) (marker, bool) {
	if a := s.at(v); a == "not" || a == "never" {
		return marker{}, false
	}
	for adverbs[s.at(v)] {
		v++
		if s.at(v-1) == "try" && (s.at(v) == "to" || s.at(v) == "and") {
			v++
		}
	}
	m := marker{start: start, verb: v}
	verb := s.at(v)
	switch verb {
	case "":
		return marker{}, false
	case "be":
		next := s.at(v + 1)
		switch {
		case next == "able" && s.at(v+2) == "to":
			m.verb = v + 3
		case strings.HasSuffix(next, "ing") && !stateGerunds[next]:
			m.verb, m.gerund = v+1, true
		default:
			return marker{}, false // "I'll be out tomorrow", "we will be closed"
		}
	case "have", "need":
		if s.at(v+1) == "to" {
			m.verb = v + 2
		}
	}
	verb = s.at(m.verb)
	if verb == "" || (notCommitments[verb] && !m.gerund) {
		return marker{}, false
	}
	if needAction && !m.gerund && !actionVerbs[verb] {
		return marker{}, false
	}
	if verb == "get" && s.at(m.verb+1) != "back" && contains(s.lw[m.verb+1:], "from") {
		return marker{}, false // "we will get access from…" is receiving
	}
	if filler(s, m.verb) || notedOnly(s, m.verb) {
		return marker{}, false
	}
	return m, true
}

// notedOnly reports acknowledgements phrased as "I will": "I'll keep that in
// mind", "I will look forward to…", "we'll go with B", "I'll take that as a
// yes".
func notedOnly(s sentence, v int) bool {
	switch s.at(v) {
	case "keep":
		return contains(s.lw[v+1:], "mind")
	case "look":
		return s.at(v+1) == "forward"
	case "go":
		return s.at(v+1) == "with" || s.at(v+1) == "for"
	case "take":
		return s.at(v+2) == "as" && (s.at(v+1) == "that" || s.at(v+1) == "it" || s.at(v+1) == "this")
	}
	return false
}

func contains(ws []string, w string) bool {
	for _, x := range ws {
		if x == w {
			return true
		}
	}
	return false
}

// filler reports polite filler: "will do", "I'll keep you posted", "I'll
// let you know" with nothing after.
func filler(s sentence, v int) bool {
	restEmpty := func(from int) bool {
		for j := from; j < len(s.lw); j++ {
			if !fillerTail[s.lw[j]] {
				return false
			}
		}
		return true
	}
	switch s.at(v) {
	case "do":
		return restEmpty(v + 1)
	case "keep":
		if s.at(v+1) != "you" {
			return false
		}
		switch s.at(v + 2) {
		case "posted", "updated", "informed":
			return restEmpty(v + 3)
		case "in":
			return s.at(v+3) == "the" && s.at(v+4) == "loop" && restEmpty(v+5)
		}
	case "let":
		return (s.at(v+1) == "you" || s.at(v+1) == "them") && s.at(v+2) == "know" && restEmpty(v+3)
	}
	return false
}
