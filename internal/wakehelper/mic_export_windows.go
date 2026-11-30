package wakehelper

import "golang.org/x/sys/windows"

// Mic is the winmm capture of the default microphone (16 kHz mono 16-bit,
// 100 ms blocks), for other in-process users such as meeting notes.
type Mic struct{ m *mic }

// ErrMicStopped is returned by Mic.Next once its stop event is signalled.
var ErrMicStopped = errMicStopped

// OpenMic opens the default capture device and starts recording; when stop
// (an event, 0 for none) is signalled, Next returns ErrMicStopped.
func OpenMic(stop windows.Handle) (*Mic, error) {
	m, err := openMic(stop)
	if err != nil {
		return nil, err
	}
	return &Mic{m}, nil
}

// Next returns the next 100 ms of audio, valid until the next call. Call it
// from one goroutine only.
func (m *Mic) Next() ([]int16, error) { return m.m.next() }

// Close stops recording and releases the device (after the last Next).
func (m *Mic) Close() { m.m.close() }
