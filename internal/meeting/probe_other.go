//go:build !windows

package meeting

import (
	"errors"
	"time"
)

// errUnsupported: meeting notes are Windows-only (Teams detection and
// loopback capture use WASAPI).
var errUnsupported = errors.New("meeting notes are not available on this system")

// Supported reports whether meeting notes work here.
func Supported() bool { return false }

type nullProbe struct{}

func (nullProbe) Sample() (Signals, error) { return Signals{}, nil }

// NewProbe returns the system's probe (never signals here).
func NewProbe() Probe { return nullProbe{} }

type nullCapturer struct{}

func (nullCapturer) Start(string, string, time.Time) (Capture, error) { return nil, errUnsupported }

// NewCapturer returns the system's capturer (always fails here).
func NewCapturer() Capturer { return nullCapturer{} }
