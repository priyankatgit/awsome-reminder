package core

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/model"
)

func pItem(id, text string) model.Item {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	return model.Item{ID: id, Kind: model.KindTodo, Text: text, TZ: "UTC", Status: model.StatusOpen, CreatedAt: now, UpdatedAt: now}
}

func promiseTo(id string, to ...string) model.Item {
	it := pItem(id, "Send the deck "+id)
	it.MailKind, it.MailTo = model.MailKindPromise, to
	return it
}

func replyFrom(id, from string) model.Item {
	it := pItem(id, "Reply to "+from)
	it.Reply, it.MailFrom = true, from
	return it
}

func awaitingFrom(id string, to ...string) model.Item {
	it := pItem(id, "Waiting on "+id)
	it.MailKind, it.MailTo = "awaiting", to
	return it
}

func meetingTask(id, text string, tags ...string) model.Item {
	it := pItem(id, text)
	it.Tags = tags
	return it
}

func prepKinds(p Prep) []string {
	out := []string{}
	for _, l := range p.Open {
		out = append(out, l.Kind)
	}
	return out
}

var clientMeeting = PrepMeeting{
	Subject: "Quarterly review",
	People: []PrepPerson{
		{Name: "Priya", Addr: "priya@client.com"},
		{Name: "Sam", Addr: "sam@client.com"},
	},
}

func TestPrepOrderAndCap(t *testing.T) {
	open := []model.Item{
		replyFrom("1", "sam@client.com"),
		meetingTask("2", "Meeting: Quarterly review (Mon 1 Dec, 11:00)", "meeting"),
		promiseTo("3", "priya@client.com"),
		awaitingFrom("4", "SAM@client.com"),
		promiseTo("5", "priya@client.com"),
	}
	p := buildPrep(clientMeeting, open)
	want := []string{"promise", "promise", "reply", "waiting"}
	if got := prepKinds(p); !reflect.DeepEqual(got, want) {
		t.Fatalf("kinds %v want %v", got, want)
	}
	if p.Open[0].ID != "3" || p.Open[1].ID != "5" {
		t.Fatalf("store order lost: %+v", p.Open)
	}
}

func TestPrepTaskShownWhenRoom(t *testing.T) {
	p := buildPrep(clientMeeting, []model.Item{meetingTask("2", "Meeting: Quarterly review (Mon 1 Dec, 11:00)", "meeting")})
	if got := prepKinds(p); !reflect.DeepEqual(got, []string{"task"}) {
		t.Fatalf("kinds %v", got)
	}
}

func TestPrepCaseInsensitive(t *testing.T) {
	m := PrepMeeting{People: []PrepPerson{{Name: "Priya", Addr: "Priya@Client.COM"}}}
	p := buildPrep(m, []model.Item{promiseTo("1", " priya@client.com")})
	if len(p.Open) != 1 {
		t.Fatalf("open %+v", p.Open)
	}
}

func TestPrepSkipsClosed(t *testing.T) {
	e := newEnv(t)
	done := promiseTo("01JD0000000000000000000001", "priya@client.com")
	done.Status = model.StatusDone
	del := replyFrom("01JD0000000000000000000002", "priya@client.com")
	del.Status = model.StatusDeleted
	rep := replyFrom("01JD0000000000000000000003", "priya@client.com")
	rep.ReplyOutcome = model.ReplyReplied
	for _, it := range []model.Item{done, del, rep} {
		if err := e.st.Put(it); err != nil {
			t.Fatal(err)
		}
	}
	p, err := e.c.MeetingPrep(clientMeeting)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Open) != 0 {
		t.Fatalf("open %+v", p.Open)
	}
	pr := promiseTo("9", "priya@client.com")
	pr.ReplyOutcome = model.ReplyDropped
	if p := buildPrep(clientMeeting, []model.Item{rep, pr}); len(p.Open) != 0 {
		t.Fatalf("open %+v", p.Open)
	}
}

func TestMeetingPrepFromStore(t *testing.T) {
	e := newEnv(t)
	if err := e.st.Put(promiseTo("01JD0000000000000000000001", "priya@client.com")); err != nil {
		t.Fatal(err)
	}
	p, err := e.c.MeetingPrep(clientMeeting)
	if err != nil || len(p.Open) != 1 || p.Open[0].ID != "01JD0000000000000000000001" {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestPrepTaskPrefix(t *testing.T) {
	const text = "Meeting: Quarterly review (Mon 1 Dec, 11:00)"
	m := PrepMeeting{Subject: "  Quarterly   review ", People: clientMeeting.People}
	if p := buildPrep(m, []model.Item{meetingTask("1", text, "meeting")}); !reflect.DeepEqual(prepKinds(p), []string{"task"}) {
		t.Fatalf("tagged: %v", prepKinds(p))
	}
	if p := buildPrep(m, []model.Item{meetingTask("1", text)}); len(p.Open) != 0 {
		t.Fatal("untagged matched")
	}
	if p := buildPrep(m, []model.Item{meetingTask("1", "Meeting: Quarterly review 2 (Mon 1 Dec, 11:00)", "meeting")}); len(p.Open) != 0 {
		t.Fatal("other subject matched")
	}
	empty := PrepMeeting{People: clientMeeting.People}
	if p := buildPrep(empty, []model.Item{meetingTask("1", "Meeting: Teams call (Mon 1 Dec, 11:00)", "meeting")}); len(p.Open) != 0 {
		t.Fatal("a meeting with no subject matched an untitled call's task")
	}
}

func TestPrepPeople(t *testing.T) {
	m := PrepMeeting{People: []PrepPerson{
		{Name: "Shah, Priya", Addr: "p@x.com"},
		{Name: "Sam Lee", Addr: "s@x.com"},
		{Name: "", Addr: "ana.ruiz@x.com"},
		{Name: "ana.ruiz@x.com", Addr: "ANA.RUIZ@x.com"},
		{Name: "Bo", Addr: "b@x.com"},
		{Name: "Cy", Addr: "c@x.com"},
	}}
	if got := firstName("Priya Shah, PhD", ""); got != "Priya" {
		t.Fatalf("suffix after a comma: %q", got)
	}
	p := buildPrep(m, nil)
	if want := []string{"Priya", "Sam", "Ana", "Bo"}; !reflect.DeepEqual(p.People, want) || p.More != 1 {
		t.Fatalf("people %v more %d", p.People, p.More)
	}
}

func TestPrepExchangeOnly(t *testing.T) {
	m := PrepMeeting{People: []PrepPerson{{Name: "Sam Lee"}}}
	p := buildPrep(m, []model.Item{replyFrom("1", "")})
	if !reflect.DeepEqual(p.People, []string{"Sam"}) || len(p.Open) != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestPrepOnceOnly(t *testing.T) {
	it := promiseTo("1", "priya@client.com")
	it.Reply, it.MailFrom = true, "priya@client.com"
	p := buildPrep(clientMeeting, []model.Item{it})
	if !reflect.DeepEqual(prepKinds(p), []string{"promise"}) {
		t.Fatalf("%v", prepKinds(p))
	}
}

func TestPrepSoloAndEmpty(t *testing.T) {
	m := clientMeeting
	m.Solo = true
	if p := buildPrep(m, []model.Item{promiseTo("1", "priya@client.com")}); !p.Empty() {
		t.Fatalf("solo not empty: %+v", p)
	}
	if p := buildPrep(PrepMeeting{Subject: "x"}, nil); !p.Empty() {
		t.Fatalf("not empty: %+v", p)
	}
	p := buildPrep(PrepMeeting{}, nil)
	if p.People == nil || p.Agenda == nil || p.Open == nil {
		t.Fatalf("nil slices: %+v", p)
	}
}

func TestPrepClips(t *testing.T) {
	it := promiseTo("1", "priya@client.com")
	it.Text = strings.Repeat("é", 100)
	m := clientMeeting
	m.Agenda = []string{"Budget", "Hiring"}
	p := buildPrep(m, []model.Item{it})
	if n := len([]rune(p.Open[0].Text)); n != 81 {
		t.Fatalf("clip %d", n)
	}
	if !reflect.DeepEqual(p.Agenda, []string{"Budget", "Hiring"}) {
		t.Fatalf("agenda %v", p.Agenda)
	}
}

// A reply awaited from a client is about the client asked (MailFrom), not
// the colleagues who were also on the To line.
func TestPrepWaitingMatchesClientNotColleague(t *testing.T) {
	it := awaitingFrom("1", "david@client.com", "sam@mycompany.test")
	it.MailFrom = "david@client.com"
	colleague := PrepMeeting{Subject: "Sync", People: []PrepPerson{{Name: "Sam", Addr: "sam@mycompany.test"}}}
	if p := buildPrep(colleague, []model.Item{it}); len(p.Open) != 0 {
		t.Fatalf("colleague meeting shows %+v", p.Open)
	}
	client := PrepMeeting{Subject: "Review", People: []PrepPerson{{Name: "David", Addr: "David@Client.com"}}}
	if got := prepKinds(buildPrep(client, []model.Item{it})); !reflect.DeepEqual(got, []string{"waiting"}) {
		t.Fatalf("client meeting kinds %v", got)
	}
}
