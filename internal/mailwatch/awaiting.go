package mailwatch

import "time"

// AwaitingCapture is what core needs to store a "Waiting on them" item: a
// question or request the user asked a client in a sent email.
type AwaitingCapture struct {
	Mail     SentMail
	To       Recipient // the client who was asked
	ToAddrs  []string  // every To address, lowercase
	Sentence string    // the ask as written
	What     string    // "confirm the go-live date"
	Due      time.Time // the chase time
	Tag      string    // the mapped project, "" for inbox
}

// Key is the awaiting item's MailKey: the email's key plus "#awaiting".
func (a AwaitingCapture) Key() string { return a.Mail.Key() + "#awaiting" }
