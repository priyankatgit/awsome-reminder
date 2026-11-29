package mailwatch

import (
	"strings"
	"unicode"

	"awesome-reminder/internal/settings"
)

// RuleLabel is how Settings names a rule: "Sender name part: noreply".
func RuleLabel(r settings.MailRule) string {
	switch r.Kind {
	case settings.MailRuleSender:
		return "Sender: " + r.Value
	case settings.MailRuleName:
		return "Sender name part: " + r.Value
	case settings.MailRuleDomain:
		return "Domain: " + r.Value
	case settings.MailRuleSubject:
		return "Subject words: " + r.Value
	case settings.MailRuleHeaders:
		return "Automated-mail headers"
	case settings.MailRuleDisplayName:
		return "Display name is the sender's domain"
	}
	return r.Kind + ": " + r.Value
}

// nameTokens splits an address's local part on - _ . + and drops trailing
// digits from each piece ("no-reply2" → "no", "reply").
func nameTokens(local string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(local, func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == '+' }) {
		if p = strings.TrimRightFunc(p, unicode.IsDigit); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func squash(s string) string {
	return strings.NewReplacer("-", "", "_", "", ".", "").Replace(strings.ToLower(s))
}

// nameMatches reports whether a sender name part rule matches the local part:
// the value equals one piece of it or several pieces in a row, separators
// ignored ("do_not_reply" matches donotreply; "abbott" does not match bot).
func nameMatches(local, value string) bool {
	want := squash(value)
	if want == "" {
		return false
	}
	toks := nameTokens(strings.ToLower(local))
	for i := range toks {
		joined := ""
		for j := i; j < len(toks); j++ {
			joined += toks[j]
			if joined == want {
				return true
			}
			if len(joined) >= len(want) {
				break
			}
		}
	}
	return false
}

func isWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b >= 0x80
}

// subjectMatches reports whether the words occur in the subject on word
// boundaries, ignoring case ("alert" matches "Alert: disk 90%", not
// "alerting"). A reply ("Re: …") is a conversation, so subject rules skip it.
func subjectMatches(subject, words string) bool {
	s := strings.ToLower(strings.TrimSpace(subject))
	for _, p := range []string{"re:", "aw:", "sv:", "antw:"} {
		if strings.HasPrefix(s, p) {
			return false
		}
	}
	w := strings.ToLower(strings.TrimSpace(words))
	if w == "" {
		return false
	}
	for from := 0; ; {
		i := strings.Index(s[from:], w)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(w)
		before := i == 0 || !isWordByte(s[i-1]) || !isWordByte(w[0])
		after := end == len(s) || !isWordByte(s[end]) || !isWordByte(w[len(w)-1])
		if before && after {
			return true
		}
		from = i + 1
	}
}

func domainMatches(dom, value string) bool {
	return dom == value || strings.HasSuffix(dom, "."+value)
}

// displayNameMatches: a display name with no space that equals the first
// label of the sender's domain ("ShopName <sales@shopname.com>").
func displayNameMatches(name, addr string) bool {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, " \t") {
		return false
	}
	first, _, _ := strings.Cut(domainOf(addr), ".")
	return first != "" && strings.EqualFold(name, first)
}

// header returns the values of the named header in raw transport headers,
// unfolding continuation lines.
func headerValues(raw, name string) []string {
	var out []string
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		k, v, ok := strings.Cut(lines[i], ":")
		if !ok || strings.ContainsAny(k, " \t") || !strings.EqualFold(k, name) {
			continue
		}
		for i+1 < len(lines) && len(lines[i+1]) > 0 && (lines[i+1][0] == ' ' || lines[i+1][0] == '\t') {
			i++
			v += " " + strings.TrimSpace(lines[i])
		}
		out = append(out, strings.TrimSpace(v))
	}
	return out
}

// automatedHeaders reports the automated-mail headers: Auto-Submitted other
// than "no", Precedence bulk/list/junk, List-Unsubscribe, List-Id, or
// X-Auto-Response-Suppress: All.
func automatedHeaders(raw string) bool {
	for _, v := range headerValues(raw, "Auto-Submitted") {
		if !strings.EqualFold(strings.TrimSpace(strings.SplitN(v, ";", 2)[0]), "no") {
			return true
		}
	}
	for _, v := range headerValues(raw, "Precedence") {
		switch strings.ToLower(v) {
		case "bulk", "list", "junk":
			return true
		}
	}
	if len(headerValues(raw, "List-Unsubscribe")) > 0 || len(headerValues(raw, "List-Id")) > 0 {
		return true
	}
	for _, v := range headerValues(raw, "X-Auto-Response-Suppress") {
		for _, p := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(p), "all") {
				return true
			}
		}
	}
	return false
}

// matchRule reports whether r excludes an email. headers is "" before the
// details are read, so the headers rule cannot match yet.
func matchRule(r settings.MailRule, sender, name, subject, headers string) bool {
	switch r.Kind {
	case settings.MailRuleSender:
		return sender != "" && sender == r.Value
	case settings.MailRuleName:
		return sender != "" && nameMatches(localOf(sender), r.Value)
	case settings.MailRuleDomain:
		return sender != "" && domainMatches(domainOf(sender), r.Value)
	case settings.MailRuleSubject:
		return subjectMatches(subject, r.Value)
	case settings.MailRuleHeaders:
		return headers != "" && automatedHeaders(headers)
	case settings.MailRuleDisplayName:
		return sender != "" && displayNameMatches(name, sender)
	}
	return false
}
