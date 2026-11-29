//go:build !windows

// Package outlook reads classic Outlook through COM on Windows; elsewhere
// it reports the feature as unsupported.
package outlook

import (
	"context"

	"awesome-reminder/internal/mailwatch"
)

// Reader is the COM reader's stand-in off Windows.
type Reader struct{}

// New returns a reader that always reports mailwatch.ErrUnsupported.
func New() *Reader { return &Reader{} }

func (*Reader) Poll(context.Context, func(mailwatch.Conn) error) error {
	return mailwatch.ErrUnsupported
}
func (*Reader) Display(context.Context, string) error { return mailwatch.ErrUnsupported }
