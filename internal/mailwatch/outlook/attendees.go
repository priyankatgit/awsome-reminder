package outlook

import (
	"strings"

	"awesome-reminder/internal/myday"
)

const (
	// olResource is Recipient.Type for rooms and equipment.
	olResource = 3
	// maxAttendees bounds the recipients read from one meeting.
	maxAttendees = 12
)

// addAttendee appends one recipient to list unless it is a resource, one of
// the user's own addresses (me, lowercase) or a duplicate (by address, or by
// name when there is no address; case-insensitive).
func addAttendee(list []myday.Attendee, me []string, typ int32, name, addr string) []myday.Attendee {
	if typ == olResource {
		return list
	}
	name = strings.TrimSpace(name)
	addr = strings.ToLower(strings.TrimSpace(addr))
	if !strings.Contains(addr, "@") {
		addr = ""
	}
	for _, m := range me {
		if addr != "" && addr == m {
			return list
		}
	}
	for _, a := range list {
		if addr != "" && a.Addr == addr {
			return list
		}
		if addr == "" && a.Addr == "" && strings.EqualFold(a.Name, name) {
			return list
		}
	}
	return append(list, myday.Attendee{Name: name, Addr: addr})
}
