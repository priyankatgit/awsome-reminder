//go:build !windows

// Package outlook reads classic Outlook through COM on Windows; elsewhere
// it reports the feature as unsupported.
package outlook

import (
	"context"

	"awesome-reminder/internal/mailwatch"
)

type reader struct{}

// New returns a reader that always reports mailwatch.ErrUnsupported.
func New() mailwatch.Reader { return reader{} }

func (reader) Poll(context.Context, func(mailwatch.Conn) error) error {
	return mailwatch.ErrUnsupported
}
func (reader) Display(context.Context, string) error { return mailwatch.ErrUnsupported }
