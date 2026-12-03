package promise

import (
	"regexp"
	"strings"
)

// fillerAsks are asks that only invite a reply and wait for nothing.
var fillerAsks = set("let me know", "let us know", "let me know if you have questions", "reach out",
	"get back to me", "feel free to reach out")

// fillerIfRe is "let me know if you have any questions", "let us know if you
// need anything else", "let me know if there are any issues".
var fillerIfRe = regexp.MustCompile(`^let (me|us) know if (you )?(have|need|there (is|are)) .*(questions|anything|concerns|issues)`)

// fillerAsk reports an ask that is only an invitation to reply, judged on the
// model's what and on the sentence.
func fillerAsk(what, sentence string) bool {
	return fillerKey(what) || fillerKey(sentence)
}

func fillerKey(s string) bool {
	k := strings.Join(strings.Fields(strings.ToLower(s)), " ")
	k = strings.TrimSpace(strings.TrimPrefix(strings.TrimRight(k, ".,;:!? "), "please "))
	if k == "" {
		return false
	}
	return fillerAsks[k] || strings.HasPrefix(k, "feel free") || strings.HasPrefix(k, "don't hesitate") ||
		strings.HasPrefix(k, "do not hesitate") || fillerIfRe.MatchString(k)
}
