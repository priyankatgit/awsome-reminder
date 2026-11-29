// Package mailwatch turns unanswered client emails in classic Outlook into
// replies owed. It holds the decisions (exclude rules, grace in working
// hours, closing, backlog) and the poll loop; Outlook itself is reached
// through the Conn interface (package outlook on Windows, a fake in tests).
//
// Nothing here logs subjects, names or addresses: counts and timings only.
package mailwatch

import (
	"errors"
	"strings"
	"time"
)

// Errors a Reader returns.
var (
	// ErrNotRunning: classic Outlook is not running (it is never started).
	ErrNotRunning = errors.New("Outlook (classic) is not running")
	// ErrBlocked: Outlook's programmatic access security refused the calls.
	ErrBlocked = errors.New("Outlook blocked access from other programs")
	// ErrUnsupported: not Windows.
	ErrUnsupported = errors.New("reading Outlook is only available on Windows")
)

// Header is one Inbox email as the cheap table read gives it.
type Header struct {
	EntryID        string
	MessageID      string // Internet Message-ID, the same on every computer
	ConversationID string
	Received       time.Time
	Subject        string
	Categories     []string
	FlagComplete   bool
	SenderName     string
	SenderAddr     string // SMTP; "" when Outlook only has an Exchange address
	// Replied: Outlook's last action on the email was Reply or Reply All
	// (PR_LAST_VERB_EXECUTED), from any client of the mailbox.
	Replied bool
}

// Key is the email's identity across computers: the lowercase Message-ID,
// else the EntryID.
func (h Header) Key() string {
	if id := strings.ToLower(strings.TrimSpace(h.MessageID)); id != "" {
		return id
	}
	return h.EntryID
}

// Details are the fields read by opening one candidate email.
type Details struct {
	SenderAddr string   // resolved SMTP address of the sender
	To, CC     []string // SMTP addresses
	Headers    string   // the transport headers
	Preview    string   // up to the first 500 characters of the plain-text body
}

// Folder is where an email now is.
type Folder int

const (
	FolderInbox Folder = iota
	FolderDeleted
	FolderArchive
	FolderOther
)

// State is what Outlook says about an email an open item came from.
type State struct {
	Found        bool // false: GetItemFromID failed (deleted for good, or moved away)
	Folder       Folder
	FlagComplete bool
	Categories   []string
	Replied      bool // last verb Reply or Reply All
}

// Capture is what core needs to store a reply owed for an email.
type Capture struct {
	Header         Header
	Details        Details
	ByCategoryOnly bool   // only the category made it a client email
	Tag            string // the mapped project, "" for inbox
}

// PreviewLimit is how much of the body is kept, in characters.
const PreviewLimit = 500

// Sender is the email's sender address, lowercase: from the details when
// read, else from the table row.
func (c Capture) Sender() string {
	if c.Details.SenderAddr != "" {
		return strings.ToLower(c.Details.SenderAddr)
	}
	return strings.ToLower(c.Header.SenderAddr)
}

func hasCategory(cats []string, want string) bool {
	want = strings.TrimSpace(want)
	for _, c := range cats {
		if strings.EqualFold(strings.TrimSpace(c), want) {
			return true
		}
	}
	return false
}

// SplitCategories splits Outlook's category string ("a, b" or "a; b").
func SplitCategories(s string) []string {
	out := []string{}
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func domainOf(addr string) string {
	_, d, _ := strings.Cut(strings.ToLower(addr), "@")
	return d
}

func localOf(addr string) string {
	l, _, _ := strings.Cut(strings.ToLower(addr), "@")
	return l
}
