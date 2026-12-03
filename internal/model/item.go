// Package model defines the Item type shared by all layers of the app.
package model

import "time"

// Kind distinguishes undated todos from reminders with a due time.
type Kind string

const (
	KindTodo     Kind = "todo"
	KindReminder Kind = "reminder"
	// KindNote is a quick note: no due time, never alerts, never counted.
	KindNote Kind = "note"
)

// Status is the lifecycle state of an Item.
type Status string

const (
	StatusOpen    Status = "open"
	StatusDone    Status = "done"
	StatusDeleted Status = "deleted"
)

// Priority values. PriorityNone is the empty string.
const (
	PriorityNone   = ""
	PriorityLow    = "low"
	PriorityMedium = "medium"
	PriorityHigh   = "high"
)

// ValidPriority reports whether p is one of the allowed priority values.
func ValidPriority(p string) bool {
	switch p {
	case PriorityNone, PriorityLow, PriorityMedium, PriorityHigh:
		return true
	}
	return false
}

// Item is a captured todo or reminder.
type Item struct {
	ID          string          `json:"id"` // ULID
	Kind        Kind            `json:"kind"`
	Text        string          `json:"text"`
	Tags        []string        `json:"tags"`      // lowercase, no '#', deduped, in input order
	DueAt       *time.Time      `json:"dueAt"`     // UTC; nil for todos
	TZ          string          `json:"tz"`        // IANA name
	RRule       string          `json:"rrule"`     // "" = not recurring
	LeadTimes   []time.Duration `json:"leadTimes"` // nil = settings default
	Status      Status          `json:"status"`
	DoneAt      *time.Time      `json:"doneAt"`
	SnoozeUntil *time.Time      `json:"snoozeUntil"`
	CreatedAt   time.Time       `json:"createdAt"`
	UpdatedAt   time.Time       `json:"updatedAt"`
	UpdatedBy   string          `json:"updatedBy"`
	Priority    string          `json:"priority"`    // "", low, medium, high
	Description string          `json:"description"` // Markdown

	Reply        bool   `json:"reply"`        // a reply is owed
	OwedTo       string `json:"owedTo"`       // who the reply is owed to
	Source       string `json:"source"`       // where the message came from
	ReplyOutcome string `json:"replyOutcome"` // "" while open, else ReplyReplied/ReplyDropped

	// Client email watch (Outlook). MailKey is "" for every other item.
	MailKey          string `json:"mailKey"`          // lowercase Internet Message-ID, else the Outlook EntryID
	MailEntryID      string `json:"mailEntryId"`      // Outlook EntryID on the computer that found it
	MailConversation string `json:"mailConversation"` // Outlook ConversationID
	MailFrom         string `json:"mailFrom"`         // sender address, lowercase
	MailByCategory   bool   `json:"mailByCategory"`   // only the Outlook category made it a client email
	MailFoundBy      string `json:"mailFoundBy"`      // device ID of the computer whose Outlook found it
	// MailKind is "" for an unanswered client email, MailKindPromise for a
	// promise the user made in a sent email, MailKindAwaiting for a reply a
	// client owes the user (an ask in a sent email).
	MailKind string `json:"mailKind"`
	// MailTo are a promise's or an awaiting item's To addresses
	// (lowercase), to notice a later email to or from the same person.
	MailTo []string `json:"mailTo"`
	// MailWroteSince is when the user last wrote to a MailTo address in
	// another conversation after the promise (nil: not since).
	MailWroteSince *time.Time `json:"mailWroteSince"`
	// SortKey is the item's place set by dragging it in a tag section
	// (ascending); 0 means never placed: such items follow the placed ones,
	// by priority then age.
	SortKey int `json:"sortKey"`
}

// MailKindPromise marks a promise item (found in the user's sent email).
const MailKindPromise = "promise"

// MailKindAwaiting marks a "Waiting on them" item: the user asked a client
// something in a sent email and waits for the answer. It is a reminder
// (DueAt is the chase time), not a reply owed (Reply is false).
const MailKindAwaiting = "awaiting"

// Reply outcomes. The empty string means the reply is still owed.
const (
	ReplyReplied = "replied"
	ReplyDropped = "dropped"
)

// Attachment is an image attached to an item's description.
type Attachment struct {
	ID                string     `json:"id"`
	ItemID            string     `json:"itemId"`
	Mime              string     `json:"mime"`
	SHA256            string     `json:"sha256"`
	Width             int        `json:"width"`
	Height            int        `json:"height"`
	Bytes             int        `json:"bytes"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
	UpdatedBy         string     `json:"updatedBy"`
	Deleted           bool       `json:"deleted"`
	UnreferencedSince *time.Time `json:"unreferencedSince"`
}

// Newer reports whether stamp a (time, device) beats stamp b under
// last-writer-wins: the later time at millisecond precision wins, and on a tie
// the lexicographically greater device ID does. Equal stamps are not newer.
func Newer(aAt time.Time, aBy string, bAt time.Time, bBy string) bool {
	am, bm := aAt.UnixMilli(), bAt.UnixMilli()
	if am != bm {
		return am > bm
	}
	return aBy > bBy
}
