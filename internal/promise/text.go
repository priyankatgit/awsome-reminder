package promise

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	originalRe  = regexp.MustCompile(`(?i)^-{2,}\s*original message\s*-{2,}$`)
	forwardRe   = regexp.MustCompile(`(?i)^-{2,}\s*forwarded message\s*-{2,}$`)
	beginFwdRe  = regexp.MustCompile(`(?i)^begin forwarded message:`)
	underlineRe = regexp.MustCompile(`^_{8,}$`)
	fromRe      = regexp.MustCompile(`(?i)^from:\s*\S`)
	headerRe    = regexp.MustCompile(`(?i)^(sent|date|to|cc|subject):`)
	inlineHdrRe = regexp.MustCompile(`(?i)\b(sent|date):\s*\S`)
	onRe        = regexp.MustCompile(`(?i)^on\s`)
	wroteRe     = regexp.MustCompile(`(?i)\bwrote:$`)
	bulletRe    = regexp.MustCompile(`^(?:[-*•·]|\d{1,2}[.)])\s+`)
)

// StripQuoted returns only what the user wrote in a plain-text sent body: it
// cuts at the first quoted-thread header ("From:" header block, "-----Original
// Message-----", the Outlook underscore separator, a forwarded-message
// header, "On … wrote:" on one or two lines) or the "-- " signature line, and
// drops ">" quoted lines.
func StripQuoted(body string) string {
	lines := strings.Split(normalizeNewlines(body), "\n")
	var out []string
	for i, raw := range lines {
		if isCut(lines, i) {
			break
		}
		if strings.HasPrefix(strings.TrimSpace(raw), ">") {
			continue
		}
		out = append(out, raw)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// isCut reports whether lines[i] starts the quoted part of the email.
func isCut(lines []string, i int) bool {
	l := strings.TrimSpace(lines[i])
	switch {
	case l == "--", originalRe.MatchString(l), forwardRe.MatchString(l),
		beginFwdRe.MatchString(l), underlineRe.MatchString(l):
		return true
	case fromRe.MatchString(l):
		if inlineHdrRe.MatchString(l) {
			return true
		}
		for j := i + 1; j < len(lines) && j <= i+4; j++ {
			if headerRe.MatchString(strings.TrimSpace(lines[j])) {
				return true
			}
		}
	case onRe.MatchString(l) && len(l) < 400:
		if wroteRe.MatchString(l) {
			return true
		}
		if i+1 < len(lines) {
			next := strings.TrimSpace(lines[i+1])
			return wroteRe.MatchString(next) && len(l)+len(next) < 400
		}
	}
	return false
}

// Sentences splits the user's text into sentences. Paragraph breaks, bullets
// and line breaks after sentence punctuation end a sentence; other line
// breaks are hard wraps and are joined. A short line ending in a comma
// ("Hi Alex,", "Thanks,") stands on its own. Abbreviations such as "e.g.",
// "etc." and "p.m." do not end a sentence, nor does a full stop followed by a
// lower-case word.
func Sentences(text string) []string {
	var lines, cur []string
	flush := func() {
		if len(cur) > 0 {
			lines = append(lines, strings.Join(cur, " "))
			cur = nil
		}
	}
	for _, line := range strings.Split(normalizeNewlines(text), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			flush()
			continue
		}
		if m := bulletRe.FindStringIndex(line); m != nil {
			flush()
			line = strings.TrimSpace(line[m[1]:])
		}
		cur = append(cur, line)
		if endsLine(line) {
			flush()
		}
	}
	flush()
	var out []string
	for _, l := range lines {
		out = append(out, splitLine(l)...)
	}
	return out
}

func endsLine(line string) bool {
	r, _ := utf8.DecodeLastRuneInString(line)
	switch r {
	case '.', '!', '?', ':', ';':
		return true
	case ',':
		return len(strings.Fields(line)) <= 3
	}
	return false
}

var abbrevs = map[string]bool{
	"e.g.": true, "eg.": true, "i.e.": true, "ie.": true, "etc.": true, "a.m.": true, "p.m.": true,
	"mr.": true, "mrs.": true, "ms.": true, "dr.": true, "vs.": true, "approx.": true, "no.": true,
	"st.": true, "jr.": true, "inc.": true, "ltd.": true, "co.": true, "fig.": true,
}

const closers = `"')]’”`

// splitLine splits one logical line at sentence-ending punctuation.
func splitLine(l string) []string {
	var out []string
	start := 0
	for i := 0; i < len(l); i++ {
		c := l[i]
		if c != '.' && c != '!' && c != '?' {
			continue
		}
		j := i + 1
		for j < len(l) && (l[j] == '.' || l[j] == '!' || l[j] == '?') {
			j++
		}
		for j < len(l) {
			r, size := utf8.DecodeRuneInString(l[j:])
			if !strings.ContainsRune(closers, r) {
				break
			}
			j += size
		}
		if j < len(l) && l[j] != ' ' {
			i = j - 1
			continue // "3.5", "example.com"
		}
		k := j
		for k < len(l) && l[k] == ' ' {
			k++
		}
		if k < len(l) && c == '.' && j == i+1 {
			w := lastWord(l[start : i+1])
			next, _ := utf8.DecodeRuneInString(l[k:])
			if abbrevs[strings.ToLower(w)] || isInitial(w) || unicode.IsLower(next) {
				i = j - 1
				continue
			}
		}
		if s := strings.TrimSpace(l[start:j]); s != "" {
			out = append(out, s)
		}
		start = k
		i = k - 1
	}
	if s := strings.TrimSpace(l[start:]); s != "" {
		out = append(out, s)
	}
	return out
}

func lastWord(s string) string {
	if i := strings.LastIndexByte(s, ' '); i >= 0 {
		return s[i+1:]
	}
	return s
}

// isInitial reports a single capital letter with a full stop ("J.").
func isInitial(w string) bool {
	return len(w) == 2 && w[1] == '.' && w[0] >= 'A' && w[0] <= 'Z'
}
