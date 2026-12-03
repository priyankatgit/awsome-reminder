package outlook

import (
	"testing"

	"awesome-reminder/internal/myday"
)

func TestAddAttendee(t *testing.T) {
	me := []string{"me@co.com"}
	var l []myday.Attendee
	l = addAttendee(l, me, 1, "Priya Shah", "Priya@Client.com")
	if len(l) != 1 || l[0].Addr != "priya@client.com" || l[0].Name != "Priya Shah" {
		t.Fatalf("first: %+v", l)
	}
	l = addAttendee(l, me, 3, "Room 4", "room4@co.com")
	l = addAttendee(l, me, 1, "Me", "ME@co.com")
	l = addAttendee(l, me, 2, "Priya Shah", "priya@client.com")
	if len(l) != 1 {
		t.Fatalf("skips: %+v", l)
	}
	l = addAttendee(l, me, 1, "Sam Lee", "/o=ExchangeLabs/cn=sam")
	if len(l) != 2 || l[1].Addr != "" || l[1].Name != "Sam Lee" {
		t.Fatalf("exchange addr: %+v", l)
	}
	l = addAttendee(l, me, 1, "Sam Lee", "")
	if len(l) != 2 {
		t.Fatalf("name dup: %+v", l)
	}
}
