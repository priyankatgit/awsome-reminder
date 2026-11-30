package voice

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

// The live meeting view uses Base with greedy decoding whatever model the
// user chose (meeting live transcript plan, ruling 4): Large v3 Turbo runs at
// about 0.8x real time per stream on a laptop CPU, Base greedy at 0.06x.
// When the chosen model is not Base, Base is kept in its own folder (the
// models folder holds only the chosen model) and runs in its own small
// engine.

// liveThreads is the live engine's thread count: a meeting is going on.
const liveThreads = 4

// LiveStatus is the state of the live model.
type LiveStatus struct {
	// State is "unavailable" (voice is not set up), "absent" (InstallLive
	// downloads Download bytes), "installing" (Done of Total) or "ready".
	State    string `json:"state"`
	Download int64  `json:"download"`
	Done     int64  `json:"done"`
	Total    int64  `json:"total"`
	Error    string `json:"error"` // the last download error
}

func (m *Manager) liveDir() string { return filepath.Join(m.c.Dir, "live") }

// liveSpec is the live model (Base) and whether the catalogue has it.
func (m *Manager) liveSpec() (ModelSpec, bool) { return LookupModel(m.c.Models, ModelBase) }

// livePathLocked is where the live model is: the chosen model's file when
// that is Base, else the live folder. m.mu is held.
func (m *Manager) livePathLocked() (string, ModelSpec, bool) {
	s, ok := m.liveSpec()
	if !ok {
		return "", s, false
	}
	if m.cfg.Model == ModelBase {
		return m.pathOf(s), s, true
	}
	return filepath.Join(m.liveDir(), s.File), s, true
}

// LiveStatus reports whether the live model is ready.
func (m *Manager) LiveStatus() LiveStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.liveStatusLocked()
}

func (m *Manager) liveStatusLocked() LiveStatus {
	if m.statusLocked().State != "ready" {
		return LiveStatus{State: "unavailable", Error: m.liveErr}
	}
	path, s, ok := m.livePathLocked()
	if !ok {
		return LiveStatus{State: "unavailable"}
	}
	if m.liveInstalling {
		return LiveStatus{State: "installing", Done: m.liveDone, Total: s.Asset.Size}
	}
	if st, err := os.Stat(path); err == nil && st.Size() == s.Asset.Size {
		return LiveStatus{State: "ready"}
	}
	return LiveStatus{State: "absent", Download: s.Asset.Size, Error: m.liveErr}
}

func (m *Manager) emitLive() {
	if m.c.OnLiveStatus == nil {
		return
	}
	m.mu.Lock()
	st := m.liveStatusLocked()
	m.mu.Unlock()
	m.c.OnLiveStatus(st)
}

// InstallLive starts the consented download of the live model when it is
// absent; progress arrives through OnLiveStatus. It returns at once.
func (m *Manager) InstallLive() error {
	m.mu.Lock()
	st := m.liveStatusLocked()
	if st.State != "absent" {
		m.mu.Unlock()
		if st.State == "unavailable" {
			return errors.New("voice: set up dictation (Settings › Voice) first")
		}
		return nil
	}
	path, s, _ := m.livePathLocked()
	ctx, cancel := context.WithCancel(context.Background())
	m.liveInstalling, m.liveCancel, m.liveDone, m.liveErr = true, cancel, 0, ""
	m.mu.Unlock()
	m.emitLive()
	go func() {
		err := os.MkdirAll(filepath.Dir(path), 0o755)
		if err == nil {
			err = Download(ctx, m.c.Client, s.Asset, path, func(done int64) {
				m.mu.Lock()
				m.liveDone = done
				m.mu.Unlock()
				m.emitLive()
			})
		}
		m.mu.Lock()
		m.liveInstalling, m.liveCancel = false, nil
		if err != nil && !errors.Is(err, context.Canceled) {
			m.liveErr = installErrText(err)
			log.Printf("voice: live model download: %v", err)
		}
		m.mu.Unlock()
		cancel()
		m.emitLive()
	}()
	return nil
}

// CancelLive stops a live model download.
func (m *Manager) CancelLive() {
	m.mu.Lock()
	c := m.liveCancel
	m.mu.Unlock()
	if c != nil {
		c()
	}
}

// liveEngine is the engine for live chunks: the main one when the chosen
// model is Base, else a small one of its own on the live model.
func (m *Manager) liveEngine() (Engine, error) {
	m.mu.Lock()
	if st := m.liveStatusLocked(); st.State != "ready" {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w (live: %s)", ErrNotReady, st.State)
	}
	if m.cfg.Model == ModelBase {
		m.mu.Unlock()
		return m.engine()
	}
	path, _, _ := m.livePathLocked()
	s := m.resolve()
	key := s.bin + "|" + path
	if m.liveEng != nil && m.liveFor == key {
		e := m.liveEng
		m.mu.Unlock()
		return e, nil
	}
	old := m.liveEng
	m.liveEng = m.c.NewEngine(s.bin, s.server, EngineConfig{Bin: s.bin, Model: path, Threads: liveThreads, Env: s.env, AudioCtx: liveAudioCtx})
	m.liveFor = key
	e := m.liveEng
	m.mu.Unlock()
	if old != nil {
		old.Close()
	}
	return e, nil
}

// liveAudioCtx sizes the encoder to a live chunk: whisper otherwise pads
// every request to 30 s, so an 8 s chunk would cost as much as 30 s. It is
// the chunk's 20 ms frames plus a margin, in steps of 64, at most 1,500
// (the full 30 s).
func liveAudioCtx(wavBytes int) int {
	frames := (wavBytes - 44) / 2 / (SampleRate / 50)
	n := (frames + 64 + 63) / 64 * 64
	return min(max(n, 128), 1500)
}
