package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"awesome-reminder/internal/dictation"
)

// ChatRequest is one prompt for the model.
type ChatRequest struct {
	System, User string
	// Schema, when set, constrains the reply to JSON matching it (llama.cpp
	// turns the schema into a grammar).
	Schema    json.RawMessage
	MaxTokens int
}

// Engine answers prompts with the local model.
type Engine interface {
	// Chat returns the model's reply. It waits while a dictation is in
	// progress, and a dictation that starts mid-reply aborts the reply and
	// runs it again afterwards.
	Chat(ctx context.Context, r ChatRequest) (string, error)
	// Running reports whether an engine process is alive.
	Running() bool
	// Close stops any engine process now.
	Close()
}

// EngineConfig configures the llama-server subprocess.
type EngineConfig struct {
	Bin, Model   string
	Threads      int
	CtxSize      int           // tokens of context (default 4096)
	Env          []string      // added to the app's environment
	Idle         time.Duration // exit after this long unused (default 60 s)
	StartTimeout time.Duration // give up loading after this (default 90 s)
	// Busy reports a dictation in progress (default dictation.Active).
	Busy func() bool
}

const (
	defaultIdle         = 60 * time.Second
	defaultStartTimeout = 90 * time.Second
	defaultCtxSize      = 4096
	healthPoll          = 100 * time.Millisecond
	busyPoll            = 250 * time.Millisecond
	// statusDLLNotFound is Windows' STATUS_DLL_NOT_FOUND exit status.
	statusDLLNotFound = 0xC0000135
)

// ErrRuntimeMissing means the engine could not load a system library (on
// Windows: the Visual C++ runtime).
var ErrRuntimeMissing = errors.New("ai: the AI engine is missing a system library; install the Microsoft Visual C++ Redistributable (x64)")

// errYielded means a reply was aborted because a dictation started.
var errYielded = errors.New("ai: yielded to dictation")

// ErrClosed means the engine was stopped for good (Remove, or the app
// quitting).
var ErrClosed = errors.New("ai: the AI engine was stopped")

// Threads is the engine's thread count: half the logical cores minus one,
// at least one, so the user's own work keeps most of the machine.
func Threads(ncpu int) int { return max(ncpu/2-1, 1) }

// ServerEngine runs llama-server, which keeps the model loaded between
// requests. It starts on the first Chat and exits after Idle without use.
type ServerEngine struct {
	c EngineConfig

	mu      sync.Mutex
	proc    *serverProc
	busy    int // callers between acquire and release
	idle    *time.Timer
	idleGen int
	closed  bool // Close was called: no new process starts
}

type serverProc struct {
	cmd      *exec.Cmd
	cancel   context.CancelFunc
	base     string
	ready    chan struct{} // closed once /health answers 200
	done     chan struct{} // closed once the process has exited
	stderr   *tail
	waitErr  error // valid after done
	timedOut atomic.Bool
}

func (p *serverProc) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// failure explains why the process exited before it was ready. Only the
// engine's own start-up lines are quoted; no prompt has been sent yet.
func (p *serverProc) failure() error {
	var ee *exec.ExitError
	if errors.As(p.waitErr, &ee) && uint32(ee.ExitCode()) == statusDLLNotFound {
		return ErrRuntimeMissing
	}
	if p.timedOut.Load() {
		return errors.New("ai: the AI engine did not start in time")
	}
	msg := strings.TrimSpace(p.stderr.String())
	if lines := strings.Split(msg, "\n"); len(lines) > 3 {
		msg = strings.Join(lines[len(lines)-3:], "\n")
	}
	if msg != "" {
		return fmt.Errorf("ai: the AI engine stopped: %s", msg)
	}
	return fmt.Errorf("ai: the AI engine stopped: %v", p.waitErr)
}

// NewServerEngine returns a stopped engine.
func NewServerEngine(c EngineConfig) *ServerEngine {
	if c.Idle == 0 {
		c.Idle = defaultIdle
	}
	if c.StartTimeout == 0 {
		c.StartTimeout = defaultStartTimeout
	}
	if c.CtxSize == 0 {
		c.CtxSize = defaultCtxSize
	}
	if c.Threads == 0 {
		c.Threads = 1
	}
	if c.Busy == nil {
		c.Busy = dictation.Active
	}
	return &ServerEngine{c: c}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// startLocked launches a process. Called with mu held.
func (s *ServerEngine) startLocked() (*serverProc, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, s.c.Bin,
		"-m", s.c.Model,
		"-t", strconv.Itoa(s.c.Threads),
		"-c", strconv.Itoa(s.c.CtxSize),
		"-np", "1",
		"-ngl", "0",
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--no-webui",
	)
	cmd.Dir = filepath.Dir(s.c.Bin)
	cmd.Env = append(os.Environ(), s.c.Env...)
	lowPriority(cmd)
	p := &serverProc{
		cmd:    cmd,
		cancel: cancel,
		base:   "http://127.0.0.1:" + strconv.Itoa(port),
		ready:  make(chan struct{}),
		done:   make(chan struct{}),
		stderr: &tail{max: 4096},
	}
	cmd.Stderr = p.stderr
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("ai: start the AI engine: %w", err)
	}
	release := afterStart(cmd.Process)
	go func() {
		p.waitErr = cmd.Wait()
		release()
		close(p.done)
	}()
	go s.awaitHealthy(p)
	return p, nil
}

func (s *ServerEngine) awaitHealthy(p *serverProc) {
	client := &http.Client{Timeout: time.Second}
	deadline := time.NewTimer(s.c.StartTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(healthPoll)
	defer tick.Stop()
	for {
		select {
		case <-p.done:
			return
		case <-deadline.C:
			p.timedOut.Store(true)
			p.cancel()
			return
		case <-tick.C:
			resp, err := client.Get(p.base + "/health")
			if err != nil {
				continue
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				close(p.ready)
				return
			}
		}
	}
}

// acquire returns a ready process, starting one if needed. Every
// successful acquire must be paired with release.
func (s *ServerEngine) acquire(ctx context.Context) (*serverProc, error) {
	if err := ctx.Err(); err != nil {
		return nil, err // never start a load nobody waits for
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrClosed
	}
	s.busy++
	s.stopIdleLocked()
	if s.proc != nil && s.proc.exited() {
		s.proc = nil
	}
	if s.proc == nil {
		p, err := s.startLocked()
		if err != nil {
			s.busy--
			s.mu.Unlock()
			return nil, err
		}
		s.proc = p
	}
	p := s.proc
	s.mu.Unlock()

	// Loading the model is heavy too: a dictation that starts meanwhile
	// stops the load (Chat starts it again afterwards).
	t := time.NewTicker(busyPoll)
	defer t.Stop()
	for {
		select {
		case <-p.ready:
			return p, nil
		case <-p.done:
			s.release(p)
			return nil, p.failure()
		case <-ctx.Done():
			s.release(p)
			return nil, ctx.Err()
		case <-t.C:
			if s.c.Busy() {
				s.mu.Lock()
				if s.proc == p && s.busy == 1 {
					s.killLocked()
				}
				s.mu.Unlock()
				s.release(p)
				return nil, errYielded
			}
		}
	}
}

// release ends a use of p and arms the idle timer when nobody else uses it.
func (s *ServerEngine) release(p *serverProc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy--
	if s.proc == p && p.exited() {
		s.proc = nil
	}
	if s.busy == 0 && s.proc != nil {
		s.idleGen++
		gen := s.idleGen
		s.idle = time.AfterFunc(s.c.Idle, func() { s.idleStop(gen) })
	}
}

func (s *ServerEngine) stopIdleLocked() {
	s.idleGen++
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
}

func (s *ServerEngine) idleStop(gen int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen != s.idleGen || s.busy > 0 {
		return
	}
	s.killLocked()
}

func (s *ServerEngine) killLocked() {
	p := s.proc
	s.proc = nil
	if p == nil {
		return
	}
	p.cancel()
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
	}
}

// waitNotBusy returns once no dictation is in progress, or ctx's error.
func (s *ServerEngine) waitNotBusy(ctx context.Context) error {
	if !s.c.Busy() {
		return nil
	}
	t := time.NewTicker(busyPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			if !s.c.Busy() {
				return nil
			}
		}
	}
}

// Chat sends r to the server. A dictation in progress delays it; one that
// starts while the model is replying aborts the reply, which runs again once
// the dictation is over.
func (s *ServerEngine) Chat(ctx context.Context, r ChatRequest) (string, error) {
	for {
		if err := s.waitNotBusy(ctx); err != nil {
			return "", err
		}
		out, err := s.chatOnce(ctx, r)
		if errors.Is(err, errYielded) && ctx.Err() == nil {
			continue
		}
		return out, err
	}
}

func (s *ServerEngine) chatOnce(ctx context.Context, r ChatRequest) (string, error) {
	p, err := s.acquire(ctx)
	if err != nil {
		return "", err
	}
	defer s.release(p)

	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var yielded atomic.Bool
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(busyPoll)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if s.c.Busy() {
					yielded.Store(true)
					cancel()
					return
				}
			}
		}
	}()

	out, err := post(rctx, p.base, r)
	if err != nil && yielded.Load() {
		return "", errYielded
	}
	return out, err
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type jsonSchema struct {
	Name   string          `json:"name"`
	Strict bool            `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}

type responseFormat struct {
	Type       string     `json:"type"`
	JSONSchema jsonSchema `json:"json_schema"`
}

type chatBody struct {
	Messages       []chatMessage   `json:"messages"`
	Temperature    float64         `json:"temperature"`
	MaxTokens      int             `json:"max_tokens,omitempty"`
	CachePrompt    bool            `json:"cache_prompt"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

func post(ctx context.Context, base string, r ChatRequest) (string, error) {
	body := chatBody{
		Messages:    []chatMessage{{"system", r.System}, {"user", r.User}},
		Temperature: 0,
		MaxTokens:   r.MaxTokens,
		CachePrompt: true,
	}
	if len(r.Schema) > 0 {
		body.ResponseFormat = &responseFormat{Type: "json_schema", JSONSchema: jsonSchema{Name: "answer", Strict: true, Schema: r.Schema}}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("ai: AI engine request failed: %w", err)
	}
	defer resp.Body.Close()
	rb, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		// The error body can quote the prompt; keep only the status.
		return "", fmt.Errorf("ai: AI engine error (HTTP %d)", resp.StatusCode)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rb, &out); err != nil || len(out.Choices) == 0 {
		return "", errors.New("ai: unexpected AI engine reply")
	}
	return out.Choices[0].Message.Content, nil
}

// Running reports whether a server process is alive.
func (s *ServerEngine) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.proc != nil && !s.proc.exited()
}

// Close stops the server for good: later requests fail with ErrClosed.
func (s *ServerEngine) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.stopIdleLocked()
	s.killLocked()
}

// killForTest kills the process behind the engine's back, as a crash would.
func (s *ServerEngine) killForTest() {
	s.mu.Lock()
	p := s.proc
	s.mu.Unlock()
	if p != nil {
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

// tail keeps the last max bytes written to it.
type tail struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, b...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = t.buf[over:]
	}
	return len(b), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
