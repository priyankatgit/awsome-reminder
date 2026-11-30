package outlook

import "regexp"

// joinRe matches an online-meeting link: Teams, Zoom, Google Meet or Webex,
// https only.
var joinRe = regexp.MustCompile(`https://(?:` +
	`teams\.microsoft\.com/l/meetup-join/[^\s<>"']+|` +
	`teams\.microsoft\.com/meet/[^\s<>"']+|` +
	`teams\.live\.com/meet/[^\s<>"']+|` +
	`(?:[a-z0-9-]+\.)?zoom\.us/j/[^\s<>"']+|` +
	`meet\.google\.com/[a-z0-9-]+|` +
	`(?:[a-z0-9-]+\.)+webex\.com/[^\s<>"']+)`)

// JoinURL returns the first online-meeting link in the given texts (the
// location first, then the body), or "".
func JoinURL(texts ...string) string {
	for _, t := range texts {
		if m := joinRe.FindString(t); m != "" {
			return trimURL(m)
		}
	}
	return ""
}

// trimURL drops punctuation a sentence put after the link.
func trimURL(u string) string {
	for len(u) > 0 {
		switch u[len(u)-1] {
		case '.', ',', ')', ']', '>', ';':
			u = u[:len(u)-1]
			continue
		}
		break
	}
	return u
}
