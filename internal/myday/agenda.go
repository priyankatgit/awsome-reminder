package myday

import (
	"strings"
	"unicode"
)

const (
	agendaMaxLines    = 3
	agendaMaxRunes    = 120
	agendaGreetingMax = 40
	agendaRuleMin     = 5
)

// joinMarkers (lower case) open the online-meeting footer of an invite;
// nothing from the first such line on is agenda.
var joinMarkers = []string{
	"microsoft teams", "join the meeting", "join zoom", "join on your computer",
	"meeting id", "passcode", "dial in", "click here to join",
}

var (
	lineBreaks  = strings.NewReplacer("\r\n", "\n", "\r", "\n")
	urlBrackets = strings.NewReplacer("<", "", ">", "")
)

// Attendee is one invitee of a meeting.
type Attendee struct {
	Name string `json:"name"`
	// Addr is the SMTP address; "" when only an Exchange address is known.
	Addr string `json:"addr"`
}

// AgendaLines picks up to three short agenda lines from an invite body: the
// text above the first rule line or online-meeting marker, minus blank,
// URL-only and greeting lines. It never returns nil.
func AgendaLines(body string) []string {
	out := []string{}
	for _, raw := range strings.Split(lineBreaks.Replace(body), "\n") {
		line := strings.Join(strings.Fields(raw), " ")
		if isRule(line) || isJoinLine(line) {
			break
		}
		if line == "" || isURLOnly(line) || isGreeting(line) {
			continue
		}
		out = append(out, clip(line))
		if len(out) == agendaMaxLines {
			break
		}
	}
	return out
}

func isRule(line string) bool {
	r := []rune(line)
	if len(r) < agendaRuleMin {
		return false
	}
	for _, c := range r {
		if c != r[0] {
			return false
		}
	}
	return r[0] == '_' || r[0] == '-' || r[0] == '='
}

func isJoinLine(line string) bool {
	l := strings.ToLower(line)
	for _, m := range joinMarkers {
		if strings.Contains(l, m) {
			return true
		}
	}
	return false
}

func isURLOnly(line string) bool {
	l := strings.ToLower(urlBrackets.Replace(line))
	if strings.ContainsAny(l, " \t") {
		return false
	}
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "www.")
}

func isGreeting(line string) bool {
	if len([]rune(line)) > agendaGreetingMax {
		return false
	}
	words := strings.FieldsFunc(strings.ToLower(line), func(r rune) bool {
		return !unicode.IsLetter(r)
	})
	if len(words) == 0 {
		return false
	}
	switch words[0] {
	case "hi", "hello", "hey", "dear":
		return true
	case "good":
		return len(words) > 1 && (words[1] == "morning" || words[1] == "afternoon" || words[1] == "evening")
	}
	return false
}

func clip(line string) string {
	r := []rune(line)
	if len(r) <= agendaMaxRunes {
		return line
	}
	return strings.TrimRight(string(r[:agendaMaxRunes-1]), " ") + "…"
}
