package ai

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"awesome-reminder/internal/voice"
)

// fakeEngine records requests and answers from reply.
type fakeEngine struct {
	mu     sync.Mutex
	reqs   []ChatRequest
	reply  func(ChatRequest) (string, error)
	closed int
}

func (f *fakeEngine) Chat(ctx context.Context, r ChatRequest) (string, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, r)
	reply := f.reply
	f.mu.Unlock()
	if reply == nil {
		return "", nil
	}
	return reply(r)
}
func (f *fakeEngine) Running() bool { return false }
func (f *fakeEngine) Close()        { f.mu.Lock(); f.closed++; f.mu.Unlock() }

func (f *fakeEngine) requests() []ChatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ChatRequest(nil), f.reqs...)
}

func sha(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func engineZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		"llama-server.exe": "server", "ggml-cpu.dll": "dll", "llama.dll": "dll",
		"llama-cli.exe": "cli", "README.md": "text",
	} {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type rig struct {
	m      *Manager
	dir    string
	eng    *fakeEngine
	mu     sync.Mutex
	status []Status
	srv    *httptest.Server
	gate   chan struct{} // when non-nil, the model download waits on it
}

func newRig(t *testing.T, mutate func(*Config)) *rig {
	t.Helper()
	r := &rig{dir: t.TempDir(), eng: &fakeEngine{}}
	zipBytes := engineZip(t)
	model := bytes.Repeat([]byte("g"), 300_000)
	mux := http.NewServeMux()
	mux.HandleFunc("/engine.zip", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(zipBytes) })
	mux.HandleFunc("/model.gguf", func(w http.ResponseWriter, req *http.Request) {
		if r.gate != nil {
			_, _ = w.Write(model[:1000])
			w.(http.Flusher).Flush()
			select {
			case <-r.gate:
			case <-req.Context().Done():
				return
			}
			_, _ = w.Write(model[1000:])
			return
		}
		_, _ = w.Write(model)
	})
	r.srv = httptest.NewServer(mux)
	t.Cleanup(r.srv.Close)
	ea := voice.Asset{Name: "AI engine", URL: r.srv.URL + "/engine.zip", SHA256: sha(zipBytes), Size: int64(len(zipBytes)), Archive: "zip"}
	spec := ModelSpec{ID: "test", Label: "Test model", File: "test.gguf", Memory: 1 << 30,
		Asset: voice.Asset{Name: "AI model", URL: r.srv.URL + "/model.gguf", SHA256: sha(model), Size: int64(len(model))}}
	c := Config{
		Dir: r.dir, GOOS: "windows", GOARCH: "amd64", EngineAsset: &ea, Model: &spec,
		NewEngine: func(EngineConfig) Engine { return r.eng },
		OnStatus:  func(s Status) { r.mu.Lock(); r.status = append(r.status, s); r.mu.Unlock() },
	}
	if mutate != nil {
		mutate(&c)
	}
	r.m = NewManager(c)
	t.Cleanup(r.m.Close)
	return r
}

func (r *rig) waitState(t *testing.T, want string) Status {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s := r.m.Status(); s.State == want {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("state %q, want %q", r.m.Status().State, want)
	return Status{}
}

func (r *rig) phases() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, s := range r.status {
		if s.State == "installing" && (len(out) == 0 || out[len(out)-1] != s.Phase) {
			out = append(out, s.Phase)
		}
	}
	return strings.Join(out, ",")
}

func TestInstall(t *testing.T) {
	r := newRig(t, nil)
	s := r.m.Status()
	if s.State != "absent" || s.Download != r.m.c.EngineAsset.Size+r.m.c.Model.Asset.Size {
		t.Fatalf("before install: %+v", s)
	}
	if !s.CheckPromises || !s.Summaries || s.Memory != 1<<30 || s.Model != "Test model" {
		t.Fatalf("defaults: %+v", s)
	}
	if err := r.m.Install(); err != nil {
		t.Fatal(err)
	}
	r.waitState(t, "ready")
	if got := r.phases(); got != "engine,model" {
		t.Errorf("phases %q", got)
	}
	ents, _ := os.ReadDir(filepath.Join(r.dir, "engine-"+EngineRelease))
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if got := strings.Join(names, ","); got != ".ok,ggml-cpu.dll,llama-server.exe,llama.dll" {
		t.Errorf("engine files %q", got)
	}
	if !r.m.Ready() {
		t.Error("Ready() = false")
	}
	if err := r.m.Install(); err == nil {
		t.Error("Install when ready should refuse")
	}
}

func TestInstallChecksum(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Model.Asset.SHA256 = strings.Repeat("0", 64) })
	if err := r.m.Install(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	s := r.waitState(t, "absent")
	if !strings.Contains(s.Error, "checksum") {
		t.Fatalf("error %q", s.Error)
	}
	if s.Download != r.m.c.Model.Asset.Size {
		t.Errorf("the engine should stay installed: download %d", s.Download)
	}
}

func TestCancelInstallAndInstallTwice(t *testing.T) {
	r := newRig(t, nil)
	r.gate = make(chan struct{})
	if err := r.m.Install(); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Install(); err != nil {
		t.Fatalf("a second Install while installing: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for r.m.Status().Phase != "model" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if err := r.m.Remove(); err == nil {
		t.Error("Remove during a download should refuse")
	}
	r.m.CancelInstall()
	s := r.waitState(t, "absent")
	if s.Error != "" {
		t.Errorf("a cancel is not an error: %q", s.Error)
	}
	if parts, _ := filepath.Glob(filepath.Join(r.dir, "models", "*.part")); len(parts) != 0 {
		t.Errorf("partial files left: %v", parts)
	}
}

func TestRemoveStopsEngine(t *testing.T) {
	r := newRig(t, nil)
	_ = r.m.Install()
	r.waitState(t, "ready")
	r.eng.reply = func(ChatRequest) (string, error) { return "A day.", nil }
	if _, err := r.m.SummarizeDay(context.Background(), []string{"x"}); err != nil {
		t.Fatal(err)
	}
	if err := r.m.SetSummaries(false); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Remove(); err != nil {
		t.Fatal(err)
	}
	if r.eng.closed == 0 {
		t.Error("Remove must stop the engine")
	}
	s := r.m.Status()
	if s.State != "absent" {
		t.Fatalf("after Remove: %+v", s)
	}
	if _, err := os.Stat(filepath.Join(r.dir, "models")); !os.IsNotExist(err) {
		t.Error("models folder left behind")
	}
	if s.Summaries {
		t.Error("Remove must keep the switches")
	}
	if _, err := r.m.SummarizeDay(context.Background(), []string{"x"}); err != ErrUnavailable {
		t.Errorf("after Remove: %v, want ErrUnavailable", err)
	}
}

func TestSwitchesPersist(t *testing.T) {
	r := newRig(t, nil)
	if err := r.m.SetCheckPromises(false); err != nil {
		t.Fatal(err)
	}
	m2 := NewManager(Config{Dir: r.dir, GOOS: "windows", GOARCH: "amd64"})
	if s := m2.Status(); s.CheckPromises || !s.Summaries {
		t.Fatalf("reloaded: %+v", s)
	}
}

func TestUnsupported(t *testing.T) {
	m := NewManager(Config{Dir: t.TempDir(), GOOS: "darwin", GOARCH: "arm64"})
	s := m.Status()
	if s.State != "unsupported" || s.Hint == "" {
		t.Fatalf("%+v", s)
	}
	if err := m.Install(); err == nil {
		t.Error("Install should refuse")
	}
}

func TestRemovesStaleFiles(t *testing.T) {
	r := newRig(t, nil)
	old := filepath.Join(r.dir, "engine-b1")
	_ = os.MkdirAll(old, 0o755)
	_ = os.MkdirAll(filepath.Join(r.dir, "models"), 0o755)
	_ = os.WriteFile(filepath.Join(r.dir, "models", "old.gguf"), []byte("x"), 0o644)
	_ = r.m.Install()
	r.waitState(t, "ready")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(old); os.IsNotExist(err) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("old engine kept")
	}
	if _, err := os.Stat(filepath.Join(r.dir, "models", "old.gguf")); !os.IsNotExist(err) {
		t.Error("old model kept")
	}
}

func TestEngineFile(t *testing.T) {
	for p, want := range map[string]bool{
		"llama-server.exe": true, "build/bin/ggml-cpu-skylakex.dll": true, `x\llama.dll`: true,
		"llama-cli.exe": false, "LICENSE-LLVM-OpenMP": true, "README.md": false, "llama-server": false,
	} {
		if EngineFile(p) != want {
			t.Errorf("EngineFile(%q) = %v", p, !want)
		}
	}
}
