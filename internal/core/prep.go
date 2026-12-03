package core

import (
	"slices"
	"strings"

	"awesome-reminder/internal/meeting"
	"awesome-reminder/internal/model"
)

const (
	prepMaxPeople = 4
	prepMaxOpen   = 4
	prepTextMax   = 80
)

// PrepPerson is one invitee of a meeting. Addr is a lowercase SMTP address,
// or "" when only an Exchange address is known.
type PrepPerson struct{ Name, Addr string }

// PrepMeeting is what the prep needs to know about a meeting.
type PrepMeeting struct {
	Subject string
	Solo    bool
	Agenda  []string
	People  []PrepPerson
}

// PrepLine is one open item shown on the heads-up card.
type PrepLine struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Kind string `json:"kind"` // promise, reply, waiting, task
}

// Prep is what the heads-up card shows about a meeting.
type Prep struct {
	People []string   `json:"people"` // first names, at most 4
	More   int        `json:"more"`
	Agenda []string   `json:"agenda"`
	Open   []PrepLine `json:"open"`
}

// Empty reports whether there is nothing to show.
func (p Prep) Empty() bool { return len(p.People) == 0 && len(p.Agenda) == 0 && len(p.Open) == 0 }

// MeetingPrep matches the open items to the meeting's people. No model call.
func (c *Core) MeetingPrep(m PrepMeeting) (Prep, error) {
	open, err := c.OpenItems()
	if err != nil {
		return Prep{}, err
	}
	return buildPrep(m, open), nil
}

func buildPrep(m PrepMeeting, open []model.Item) Prep {
	p := Prep{People: []string{}, Agenda: []string{}, Open: []PrepLine{}}
	if m.Solo {
		return p
	}
	addrs := map[string]bool{}
	seen := map[string]bool{}
	var names []string
	for _, a := range m.People {
		addr := strings.ToLower(strings.TrimSpace(a.Addr))
		key := addr
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(a.Name))
		}
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if addr != "" {
			addrs[addr] = true
		}
		if n := firstName(a.Name, addr); n != "" {
			names = append(names, n)
		}
	}
	if len(names) > prepMaxPeople {
		p.More = len(names) - prepMaxPeople
		names = names[:prepMaxPeople]
	}
	if names != nil {
		p.People = names
	}
	p.Agenda = append(p.Agenda, m.Agenda...)

	prefix := meeting.TaskPrefix(m.Subject)
	used := map[string]bool{}
	add := func(kind string, match func(model.Item) bool) {
		for _, it := range open {
			if len(p.Open) >= prepMaxOpen {
				return
			}
			if used[it.ID] || it.Status != model.StatusOpen || !match(it) {
				continue
			}
			used[it.ID] = true
			p.Open = append(p.Open, PrepLine{ID: it.ID, Text: cutRunes(it.Text, prepTextMax), Kind: kind})
		}
	}
	toAttendee := func(it model.Item) bool {
		return slices.ContainsFunc(it.MailTo, func(a string) bool { return addrs[strings.ToLower(strings.TrimSpace(a))] })
	}
	add("promise", func(it model.Item) bool {
		return it.ReplyOutcome == "" && it.MailKind == model.MailKindPromise && toAttendee(it)
	})
	add("reply", func(it model.Item) bool {
		return it.Reply && it.ReplyOutcome == "" && it.MailKind == "" && addrs[strings.ToLower(strings.TrimSpace(it.MailFrom))]
	})
	// A reply awaited is about the client asked (MailFrom), not colleagues who
	// were also on the To line; MailTo only when MailFrom is missing.
	add("waiting", func(it model.Item) bool {
		if it.MailKind != model.MailKindAwaiting {
			return false
		}
		if from := strings.ToLower(strings.TrimSpace(it.MailFrom)); from != "" {
			return addrs[from]
		}
		return toAttendee(it)
	})
	// A meeting with no subject would match every untitled Teams call's task.
	if strings.TrimSpace(m.Subject) != "" {
		add("task", func(it model.Item) bool {
			return slices.Contains(it.Tags, meeting.Tag) && strings.HasPrefix(it.Text, prefix)
		})
	}
	return p
}

// firstName is the name to show for an invitee: "Last, First" (one word
// before the comma) gives First, else the first word ("Priya Shah, PhD"
// gives Priya); with no usable name, the address's local part up to
// the first '.', '_' or '-', capitalised.
func firstName(name, addr string) string {
	name = strings.Join(strings.Fields(name), " ")
	if name != "" && !strings.Contains(name, "@") {
		if last, first, ok := strings.Cut(name, ","); ok && len(strings.Fields(last)) == 1 {
			if f := strings.Fields(first); len(f) > 0 {
				return f[0]
			}
		}
		return strings.TrimRight(strings.Fields(name)[0], ",")
	}
	local, _, _ := strings.Cut(strings.TrimSpace(addr), "@")
	if local == "" {
		local, _, _ = strings.Cut(name, "@")
	}
	if i := strings.IndexAny(local, "._-"); i >= 0 {
		local = local[:i]
	}
	r := []rune(local)
	if len(r) == 0 {
		return ""
	}
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}
