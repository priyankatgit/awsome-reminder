package outlook

import "testing"

// Made-up links only.
func TestJoinURL(t *testing.T) {
	cases := []struct {
		texts []string
		want  string
	}{
		{[]string{"Room 4", "Join: https://teams.microsoft.com/l/meetup-join/19%3ameeting_abc%40thread.v2/0?context=x\r\nMore"},
			"https://teams.microsoft.com/l/meetup-join/19%3ameeting_abc%40thread.v2/0?context=x"},
		{[]string{"https://us02web.zoom.us/j/123456789?pwd=abc", "https://teams.microsoft.com/l/meetup-join/z"}, "https://us02web.zoom.us/j/123456789?pwd=abc"},
		{[]string{"", "See https://meet.google.com/abc-defg-hij."}, "https://meet.google.com/abc-defg-hij"},
		{[]string{"(https://acme.webex.com/meet/pat)"}, "https://acme.webex.com/meet/pat"},
		{[]string{"Room 4", "http://teams.microsoft.com/l/meetup-join/insecure and https://example.com/x"}, ""},
	}
	for _, c := range cases {
		if got := JoinURL(c.texts...); got != c.want {
			t.Errorf("%q: got %q, want %q", c.texts, got, c.want)
		}
	}
}
