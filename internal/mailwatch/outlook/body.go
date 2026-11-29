package outlook

import (
	"regexp"
	"strings"
)

// quoteStart matches the first line of a quoted earlier message in a plain
// text body: Outlook's "-----Original Message-----" or its "From: … / Sent:"
// header block, a "On <date>, <name> wrote:" line, or a "> " quote.
var quoteStart = []*regexp.Regexp{
	regexp.MustCompile(`^-{2,}\s*Original Message\s*-{2,}`),
	regexp.MustCompile(`^_{10,}$`), // Outlook's rule above the From: block
	regexp.MustCompile(`^On .{4,200}wrote:$`),
	regexp.MustCompile(`^>`),
}

var fromHeader = regexp.MustCompile(`^From:\s`)
var sentHeader = regexp.MustCompile(`^(Sent|Date):\s`)

// PlainBody is the start of an email's plain-text body: the quoted thread
// (an earlier message below the reply) removed, blank lines dropped, runs
// of spaces collapsed, and at most limit characters (limit <= 0: no cut).
func PlainBody(body string, limit int) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	var kept []string
	n := 0
	for i, l := range lines {
		l = strings.Join(strings.Fields(l), " ")
		if l == "" {
			continue
		}
		if quoted(l, lines, i) {
			break
		}
		kept = append(kept, l)
		n += len([]rune(l)) + 1
		if limit > 0 && n > limit {
			break
		}
	}
	r := []rune(strings.Join(kept, "\n"))
	if limit > 0 && len(r) > limit {
		r = r[:limit]
	}
	return string(r)
}

func quoted(l string, lines []string, i int) bool {
	for _, re := range quoteStart {
		if re.MatchString(l) {
			return true
		}
	}
	// "From: …" followed within a few lines by "Sent:" / "Date:".
	if fromHeader.MatchString(l) {
		for j := i + 1; j < len(lines) && j <= i+3; j++ {
			if sentHeader.MatchString(strings.TrimSpace(lines[j])) {
				return true
			}
		}
	}
	return false
}
