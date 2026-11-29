package outlook

import (
	"strings"
	"testing"
)

// Made-up text only.
func TestPlainBody(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"outlook header block": {
			"Hi,\r\n\r\nI will get back to you by EOD.\r\n\r\nThanks\r\n________________________________\r\nFrom: Ana Diaz <ana@client-a.com>\r\nSent: Monday\r\nSubject: Re: draft\r\n\r\nOld text",
			"Hi,\nI will get back to you by EOD.\nThanks",
		},
		"from block without the rule": {
			"Sure.\nFrom: Ana Diaz <ana@client-a.com>\nSent: Monday, 2 November 2026 10:00\nTo: Me\nOld",
			"Sure.",
		},
		"original message": {"Done.\n-----Original Message-----\nFrom: x\nold", "Done."},
		"on wrote":         {"Looks good.\n\nOn Mon, 2 Nov 2026 at 10:00, Ana Diaz <ana@client-a.com> wrote:\n> old", "Looks good."},
		"chevron quote":    {"Yes\n> earlier\n> more", "Yes"},
		"from in the text": {"From: the design team we need two pages.\nThanks", "From: the design team we need two pages.\nThanks"},
		"spaces":           {"  a   b \n\n\n c ", "a b\nc"},
	}
	for name, c := range cases {
		if got := PlainBody(c.in, 0); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	long := strings.Repeat("word ", 300)
	if got := PlainBody(long, 500); len([]rune(got)) != 500 {
		t.Fatalf("limit: %d", len([]rune(got)))
	}
}
