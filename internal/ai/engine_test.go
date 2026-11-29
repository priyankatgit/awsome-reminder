package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestMain doubles as a fake llama-server: with FAKE_LLAMA=server the test
// binary answers /health and /v1/chat/completions; with "crash" it prints a
// load error and exits.
func TestMain(m *testing.M) {
	switch os.Getenv("FAKE_LLAMA") {
	case "":
		os.Exit(m.Run())
	case "server":
		fakeServer()
	case "crash":
		fmt.Fprintln(os.Stderr, "llama_model_load: error loading model")
		os.Exit(3)
	}
	os.Exit(0)
}

func argAfter(flag string) string {
	for i, a := range os.Args {
		if a == flag && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
	}
	return ""
}

// bump appends one line to file and returns the line count.
func bump(file, line string) int {
	f, _ := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	fmt.Fprintln(f, line)
	f.Close()
	b, _ := os.ReadFile(file)
	return len(strings.Fields(string(b)))
}

func fakeServer() {
	if f := os.Getenv("FAKE_PIDFILE"); f != "" {
		bump(f, fmt.Sprint(os.Getpid()))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var body chatBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 2 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		n := bump(os.Getenv("FAKE_COUNT"), "x")
		if n == 1 && os.Getenv("FAKE_SLOW_FIRST") == "1" {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
		content := fmt.Sprintf("reply %d", n)
		if os.Getenv("FAKE_ECHO") == "1" {
			b, _ := json.Marshal(map[string]any{
				"threads": argAfter("-t"), "host": argAfter("--host"), "schema": body.ResponseFormat != nil,
				"temperature": body.Temperature, "user": body.Messages[1].Content,
			})
			content = string(b)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": content}}},
		})
	})
	_ = http.ListenAndServe(argAfter("--host")+":"+argAfter("--port"), mux)
}

type fake struct {
	cfg     EngineConfig
	pidfile string
	busy    atomic.Bool
}

func newFake(t *testing.T, mode string, env ...string) *fake {
	t.Helper()
	dir := t.TempDir()
	f := &fake{pidfile: filepath.Join(dir, "pids")}
	f.cfg = EngineConfig{
		Bin:     os.Args[0],
		Model:   "model.gguf",
		Threads: 3,
		Env:     append([]string{"FAKE_LLAMA=" + mode, "FAKE_PIDFILE=" + f.pidfile, "FAKE_COUNT=" + filepath.Join(dir, "count")}, env...),
		Busy:    f.busy.Load,
	}
	return f
}

func (f *fake) pids() []string {
	b, _ := os.ReadFile(f.pidfile)
	return strings.Fields(string(b))
}

func TestEngineChats(t *testing.T) {
	f := newFake(t, "server", "FAKE_ECHO=1")
	e := NewServerEngine(f.cfg)
	defer e.Close()
	out, err := e.Chat(context.Background(), ChatRequest{System: "s", User: "hello", Schema: json.RawMessage(`{"type":"object"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("reply %q: %v", out, err)
	}
	if got["threads"] != "3" || got["host"] != "127.0.0.1" || got["schema"] != true || got["temperature"] != 0.0 || got["user"] != "hello" {
		t.Errorf("request as the server saw it: %v", got)
	}
	if !e.Running() {
		t.Error("engine should stay up until idle")
	}
}

func TestEngineReusesAndIdlesOut(t *testing.T) {
	f := newFake(t, "server")
	f.cfg.Idle = 300 * time.Millisecond
	e := NewServerEngine(f.cfg)
	defer e.Close()
	for i := 0; i < 2; i++ {
		if _, err := e.Chat(context.Background(), ChatRequest{User: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(f.pids()); n != 1 {
		t.Fatalf("%d processes for two chats, want 1", n)
	}
	deadline := time.Now().Add(5 * time.Second)
	for e.Running() && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if e.Running() {
		t.Fatal("engine still running after idle")
	}
}

func TestEngineRestartsAfterCrash(t *testing.T) {
	f := newFake(t, "server")
	e := NewServerEngine(f.cfg)
	defer e.Close()
	if _, err := e.Chat(context.Background(), ChatRequest{User: "x"}); err != nil {
		t.Fatal(err)
	}
	e.killForTest()
	if _, err := e.Chat(context.Background(), ChatRequest{User: "x"}); err != nil {
		t.Fatalf("after a crash: %v", err)
	}
	if n := len(f.pids()); n != 2 {
		t.Fatalf("%d processes, want 2", n)
	}
}

func TestEngineStartFailure(t *testing.T) {
	f := newFake(t, "crash")
	e := NewServerEngine(f.cfg)
	defer e.Close()
	_, err := e.Chat(context.Background(), ChatRequest{User: "x"})
	if err == nil || !strings.Contains(err.Error(), "error loading model") {
		t.Fatalf("err = %v, want the engine's last stderr line", err)
	}
}

func TestDictationAbortsAndRetries(t *testing.T) {
	f := newFake(t, "server", "FAKE_SLOW_FIRST=1")
	e := NewServerEngine(f.cfg)
	defer e.Close()
	go func() {
		time.Sleep(600 * time.Millisecond)
		f.busy.Store(true)
		time.Sleep(700 * time.Millisecond)
		f.busy.Store(false)
	}()
	start := time.Now()
	out, err := e.Chat(context.Background(), ChatRequest{User: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if out != "reply 2" {
		t.Fatalf("reply = %q, want the retried second reply", out)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Fatalf("took %v: the slow first reply was not aborted", d)
	}
}

func TestEngineWaitsForDictation(t *testing.T) {
	f := newFake(t, "server")
	f.busy.Store(true)
	e := NewServerEngine(f.cfg)
	defer e.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	if _, err := e.Chat(ctx, ChatRequest{User: "x"}); err != context.DeadlineExceeded {
		t.Fatalf("err = %v, want to wait out the deadline", err)
	}
	if len(f.pids()) != 0 {
		t.Fatal("the engine started during a dictation")
	}
}

func TestThreads(t *testing.T) {
	for ncpu, want := range map[int]int{16: 7, 8: 3, 4: 1, 2: 1, 1: 1} {
		if got := Threads(ncpu); got != want {
			t.Errorf("Threads(%d) = %d, want %d", ncpu, got, want)
		}
	}
}
