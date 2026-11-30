//go:build !windows

// Package outlook reads classic Outlook through COM on Windows; elsewhere
// it reports the feature as unsupported.
package outlook

import (
	"context"
	"time"

	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/myday"
)

// Reader is the COM reader's stand-in off Windows.
type Reader struct{}

// New returns a reader that always reports mailwatch.ErrUnsupported.
func New() *Reader { return &Reader{} }

func (*Reader) Poll(context.Context, func(mailwatch.Conn) error) error {
	return mailwatch.ErrUnsupported
}
func (*Reader) Display(context.Context, string) error { return mailwatch.ErrUnsupported }

// Meetings reports mailwatch.ErrUnsupported.
func (*Reader) Meetings(context.Context, time.Time, time.Time) ([]myday.Meeting, error) {
	return nil, mailwatch.ErrUnsupported
}
