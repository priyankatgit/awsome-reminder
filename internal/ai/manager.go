package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"awesome-reminder/internal/voice"
)

// Status is what Settings needs to know about local AI.
type Status struct {
	// State is "unsupported" (see Hint), "absent" (a consented download of
	// Download bytes makes it ready), "installing" (see Phase/Done/Total) or
	// "ready".
	State    string `json:"state"`
	Phase    string `json:"phase"`    // "engine" | "model" while installing
	Done     int64  `json:"done"`     // bytes downloaded so far
	Total    int64  `json:"total"`    // bytes this install downloads
	Download int64  `json:"download"` // bytes still to download (absent)
	Error    string `json:"error"`    // last install error, "" if none
	Hint     string `json:"hint"`     // why it is unsupported
	Model    string `json:"model"`    // the model's label
	// Disk is the bytes the AI files take once installed (or will take).
	Disk int64 `json:"disk"`
	// Memory is the engine's working set while it answers (bytes).
	Memory int64 `json:"memory"`
	// CheckPromises: "Use AI to check promises".
	CheckPromises bool `json:"checkPromises"`
	// Summaries: "Summarize my day" and "Summarize this email".
	Summaries bool `json:"summaries"`
}

const hintUnsupported = "Local AI is available on Windows (64-bit) only."

const (
	okFile      = ".ok"
	configFile  = "ai.json"
	statusEvery = 100 * time.Millisecond
	// engineDisk is the unpacked engine's size (llama-server and its DLLs:
	// 53 389 824 bytes for b12645), for the disk figure in Settings.
	engineDisk = 53_400_000
)

// Config configures a Manager. Zero fields get production defaults.
type Config struct {
	Dir          string // the AI folder (paths.Layout.AI)
	GOOS, GOARCH string
	Client       *http.Client
	OnStatus     func(Status)
	NewEngine    func(EngineConfig) Engine
	EngineAsset  *voice.Asset // test override for EngineAsset(GOOS, GOARCH)
	Model        *ModelSpec   // test override for Model
	Busy         func() bool  // dictation in progress (default dictation.Active)
}

type settingsFile struct {
	CheckPromises bool `json:"checkPromises"`
	Summaries     bool `json:"summaries"`
}

// Manager owns the AI files, the consented install, the switches and the
// engine.
type Manager struct {
	c Config

	mu         sync.Mutex
	installing bool
	cancel     context.CancelFunc
	prog       Status
	lastErr    string
	lastEmit   time.Time
	eng        Engine
	removing   bool // Remove is deleting the files: no engine, no install
	cfg        settingsFile
}

// NewManager fills in defaults and reads ai.json.
func NewManager(c Config) *Manager {
	if c.GOOS == "" {
		c.GOOS, c.GOARCH = runtime.GOOS, runtime.GOARCH
	}
	if c.Client == nil {
		c.Client = &http.Client{}
	}
	if c.NewEngine == nil {
		c.NewEngine = func(ec EngineConfig) Engine { return NewServerEngine(ec) }
	}
	if c.EngineAsset == nil {
		if a, ok := EngineAsset(c.GOOS, c.GOARCH); ok {
			c.EngineAsset = &a
		}
	}
	if c.Model == nil {
		m := Model
		c.Model = &m
	}
	m := &Manager{c: c, cfg: settingsFile{CheckPromises: true, Summaries: true}}
	if b, err := os.ReadFile(filepath.Join(c.Dir, configFile)); err == nil {
		var f settingsFile
		if json.Unmarshal(b, &f) == nil {
			m.cfg = f
		}
	}
	// A download cut short by quitting leaves its partial file behind.
	if parts, _ := filepath.Glob(filepath.Join(m.modelsDir(), "*.part")); len(parts) > 0 {
		for _, p := range parts {
			_ = os.Remove(p)
		}
	}
	return m
}

func (m *Manager) engineDir() string { return filepath.Join(m.c.Dir, "engine-"+EngineRelease) }
func (m *Manager) modelsDir() string { return filepath.Join(m.c.Dir, "models") }
func (m *Manager) modelPath() string { return filepath.Join(m.modelsDir(), m.c.Model.File) }
func (m *Manager) enginePath() string {
	return filepath.Join(m.engineDir(), "llama-server.exe")
}

func (m *Manager) engineInstalled() bool {
	b, err := os.ReadFile(filepath.Join(m.engineDir(), okFile))
	return err == nil && string(b) == EngineRelease
}

func (m *Manager) modelInstalled() bool {
	st, err := os.Stat(m.modelPath())
	return err == nil && st.Size() == m.c.Model.Asset.Size
}

// Status reports the current state.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

func (m *Manager) statusLocked() Status {
	st := Status{
		Model:         m.c.Model.Label,
		Disk:          engineDisk + m.c.Model.Asset.Size,
		Memory:        m.c.Model.Memory,
		CheckPromises: m.cfg.CheckPromises,
		Summaries:     m.cfg.Summaries,
		Error:         m.lastErr,
	}
	if m.c.EngineAsset == nil {
		st.State, st.Hint = "unsupported", hintUnsupported
		return st
	}
	if m.installing {
		p := m.prog
		st.State, st.Phase, st.Done, st.Total, st.Error = "installing", p.Phase, p.Done, p.Total, ""
		return st
	}
	if !m.engineInstalled() {
		st.Download += m.c.EngineAsset.Size
	}
	if !m.modelInstalled() {
		st.Download += m.c.Model.Asset.Size
	}
	if st.Download > 0 {
		st.State = "absent"
	} else {
		st.State = "ready"
	}
	return st
}

// Ready reports whether the engine and model are installed.
func (m *Manager) Ready() bool { return m.Status().State == "ready" }

func (m *Manager) emit(force bool) {
	m.mu.Lock()
	if !force && time.Since(m.lastEmit) < statusEvery {
		m.mu.Unlock()
		return
	}
	m.lastEmit = time.Now()
	st := m.statusLocked()
	m.mu.Unlock()
	if m.c.OnStatus != nil {
		m.c.OnStatus(st)
	}
}

// Install starts the consented download of whatever is missing; progress
// arrives through OnStatus. It returns at once.
func (m *Manager) Install() error {
	m.mu.Lock()
	if m.installing {
		m.mu.Unlock()
		return nil
	}
	if m.removing {
		m.mu.Unlock()
		return errors.New("ai: the AI files are being removed")
	}
	st := m.statusLocked()
	if st.State != "absent" {
		m.mu.Unlock()
		return fmt.Errorf("ai: nothing to install (%s)", st.State)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.installing, m.cancel, m.lastErr = true, cancel, ""
	phase := "model"
	if !m.engineInstalled() {
		phase = "engine"
	}
	m.prog = Status{Phase: phase, Total: st.Download}
	m.mu.Unlock()
	m.emit(true)

	go func() {
		err := m.install(ctx)
		m.mu.Lock()
		m.installing, m.cancel = false, nil
		switch {
		case err == nil:
			m.lastErr = ""
		case errors.Is(err, context.Canceled):
			m.lastErr = ""
		default:
			m.lastErr = installErrText(err)
			log.Printf("ai: install: %v", err)
		}
		m.mu.Unlock()
		cancel()
		if err == nil {
			m.removeStale()
		}
		m.emit(true)
	}()
	return nil
}

func (m *Manager) install(ctx context.Context) error {
	var base int64
	progress := func(phase string, size int64) func(int64) {
		return func(done int64) {
			m.mu.Lock()
			force := m.prog.Phase != phase || done == size
			m.prog.Phase, m.prog.Done = phase, base+done
			m.mu.Unlock()
			m.emit(force)
		}
	}
	if err := os.MkdirAll(m.c.Dir, 0o755); err != nil {
		return err
	}
	if !m.engineInstalled() {
		a := *m.c.EngineAsset
		report := progress("engine", a.Size)
		report(0)
		archive := filepath.Join(m.c.Dir, "engine-"+EngineRelease+"."+a.Archive)
		if err := voice.Download(ctx, m.c.Client, a, archive, report); err != nil {
			return err
		}
		dir := m.engineDir()
		_ = os.RemoveAll(dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		err := voice.Extract(archive, a.Archive, dir, EngineFile)
		os.Remove(archive)
		if err != nil {
			return fmt.Errorf("ai: unpack the AI engine: %w", err)
		}
		if err := os.WriteFile(filepath.Join(dir, okFile), []byte(EngineRelease), 0o644); err != nil {
			return err
		}
		base += a.Size
	}
	if !m.modelInstalled() {
		a := m.c.Model.Asset
		report := progress("model", a.Size)
		report(0)
		if err := os.MkdirAll(m.modelsDir(), 0o755); err != nil {
			return err
		}
		if err := voice.Download(ctx, m.c.Client, a, m.modelPath(), report); err != nil {
			return err
		}
	}
	return nil
}

// removeStale deletes engines of other releases and other model files, so
// an update never leaves gigabytes behind. Failures are only logged.
func (m *Manager) removeStale() {
	if dirs, _ := filepath.Glob(filepath.Join(m.c.Dir, "engine-*")); len(dirs) > 0 {
		for _, d := range dirs {
			if filepath.Base(d) != filepath.Base(m.engineDir()) {
				if err := os.RemoveAll(d); err != nil {
					log.Printf("ai: remove old engine %s: %v", filepath.Base(d), err)
				}
			}
		}
	}
	if files, _ := filepath.Glob(filepath.Join(m.modelsDir(), "*.gguf")); len(files) > 0 {
		for _, f := range files {
			if filepath.Base(f) != m.c.Model.File {
				if err := os.Remove(f); err != nil {
					log.Printf("ai: remove old model %s: %v", filepath.Base(f), err)
				}
			}
		}
	}
}

// installErrText is the install error as Settings shows it.
func installErrText(err error) string {
	if errors.Is(err, voice.ErrChecksum) {
		return "The download did not match its checksum and was discarded. Try again."
	}
	msg := err.Error()
	for _, p := range []string{"ai: ", "voice: "} {
		msg = strings.TrimPrefix(msg, p)
	}
	return "Download failed: " + msg
}

// CancelInstall stops a running install; the state returns to "absent".
func (m *Manager) CancelInstall() {
	m.mu.Lock()
	cancel := m.cancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Remove stops the engine and deletes the engine and the model; ai.json
// (the switches) stays. It is refused while a download runs.
func (m *Manager) Remove() error {
	m.mu.Lock()
	if m.installing {
		m.mu.Unlock()
		return errors.New("ai: a download is running; cancel it first")
	}
	if m.removing {
		m.mu.Unlock()
		return nil
	}
	// While removing, engine() refuses, so no request can start a new
	// engine over files being deleted; Close is final for the old one, so a
	// request waiting on it fails instead of restarting it.
	m.removing = true
	e := m.eng
	m.eng = nil
	m.lastErr = ""
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.removing = false
		m.mu.Unlock()
		m.emit(true)
	}()
	if e != nil {
		e.Close()
	}
	var errs []error
	if dirs, _ := filepath.Glob(filepath.Join(m.c.Dir, "engine-*")); len(dirs) > 0 {
		for _, d := range dirs {
			errs = append(errs, os.RemoveAll(d))
		}
	}
	errs = append(errs, os.RemoveAll(m.modelsDir()))
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("ai: remove the AI files: %w", err)
	}
	return nil
}

// SetCheckPromises saves "Use AI to check promises".
func (m *Manager) SetCheckPromises(on bool) error {
	return m.saveSwitch(func(f *settingsFile) { f.CheckPromises = on })
}

// SetSummaries saves "Summaries".
func (m *Manager) SetSummaries(on bool) error {
	return m.saveSwitch(func(f *settingsFile) { f.Summaries = on })
}

func (m *Manager) saveSwitch(set func(*settingsFile)) error {
	m.mu.Lock()
	next := m.cfg
	set(&next)
	b, _ := json.MarshalIndent(next, "", "  ")
	err := os.MkdirAll(m.c.Dir, 0o755)
	if err == nil {
		tmp := filepath.Join(m.c.Dir, configFile+".tmp")
		if err = os.WriteFile(tmp, b, 0o644); err == nil {
			err = os.Rename(tmp, filepath.Join(m.c.Dir, configFile))
		}
	}
	if err == nil {
		m.cfg = next
	}
	m.mu.Unlock()
	if err != nil {
		return fmt.Errorf("ai: save the AI settings: %w", err)
	}
	m.emit(true)
	return nil
}

// engine returns the engine, creating it once the files are installed.
func (m *Manager) engine() (Engine, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.removing || m.statusLocked().State != "ready" {
		return nil, ErrUnavailable
	}
	if m.eng == nil {
		m.eng = m.c.NewEngine(EngineConfig{
			Bin:     m.enginePath(),
			Model:   m.modelPath(),
			Threads: Threads(runtime.NumCPU()),
			Busy:    m.c.Busy,
		})
	}
	return m.eng, nil
}

// Close cancels an install and stops the engine.
func (m *Manager) Close() {
	m.CancelInstall()
	m.mu.Lock()
	e := m.eng
	m.mu.Unlock()
	if e != nil {
		e.Close()
	}
}
