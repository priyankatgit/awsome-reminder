// Package meeting turns Teams meetings into #meeting tasks with a local
// transcript (docs/superpowers/specs/2026-11-29-meeting-notes-design.md):
// it notices a meeting (Teams plays audio and uses the microphone), asks
// once, captures the microphone ("Me") and the system output ("Others") to
// WAV files, transcribes them after the meeting with the dictation engine,
// and files the task. Everything stays on this computer.
package meeting

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Modes: ask before each meeting, or start by itself.
const (
	ModeAsk    = "ask"
	ModeAlways = "always"
)

// Config is the per-device "Meetings" settings (meeting.json in the
// meeting folder). The zero value is the default: off, ask, audio deleted,
// transcripts kept off the sync.
type Config struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"` // ModeAsk or ModeAlways
	// KeepAudio keeps the recording for 7 days after it is transcribed.
	KeepAudio bool `json:"keepAudio"`
	// SyncTranscripts lets transcript attachments sync to Atlas ("Don't
	// sync transcripts" is its opposite, on by default).
	SyncTranscripts bool `json:"syncTranscripts"`
	// Live shows a live transcript while the meeting records (the small Base
	// speech model, a one-time 148 MB download when another is chosen).
	Live bool `json:"live"`
}

const configFile = "meeting.json"

// normalize fixes an unknown mode.
func (c Config) normalize() Config {
	if c.Mode != ModeAlways {
		c.Mode = ModeAsk
	}
	return c
}

// LoadConfig reads dir/meeting.json; a missing or unreadable file gives the
// defaults.
func LoadConfig(dir string) Config {
	var c Config
	if b, err := os.ReadFile(filepath.Join(dir, configFile)); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	return c.normalize()
}

// SaveConfig writes dir/meeting.json atomically.
func SaveConfig(dir string, c Config) error {
	b, err := json.MarshalIndent(c.normalize(), "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, configFile), b)
}

// writeAtomic writes data to a temp file beside path, then renames it.
func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(f.Name())
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		os.Remove(f.Name())
		return err
	}
	return nil
}
