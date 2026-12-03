package meeting

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/voice"
)

func TestConfigDefaults(t *testing.T) {
	dir := t.TempDir()
	if c := LoadConfig(dir); c != (Config{Mode: ModeAsk}) {
		t.Fatalf("defaults %+v", c)
	}
	want := Config{Enabled: true, Mode: ModeAlways, KeepAudio: true, SyncTranscripts: true}
	if err := SaveConfig(dir, want); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfig(dir); c != want {
		t.Fatalf("round trip %+v", c)
	}
	os.WriteFile(filepath.Join(dir, configFile), []byte(`{"enabled":true,"mode":"weird"}`), 0o644)
	if c := LoadConfig(dir); c.Mode != ModeAsk || !c.Enabled {
		t.Fatalf("unknown mode %+v", c)
	}
}

func f32le(vals ...float32) []byte {
	b := make([]byte, 4*len(vals))
	for i, v := range vals {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	return b
}

func TestResample48kStereoFloat(t *testing.T) {
	r := NewResampler(Format{Rate: 48000, Channels: 2, Bits: 32, Float: true})
	// One second of a 440 Hz tone on the left channel only, in odd-sized
	// blocks (a block may end mid-frame).
	var raw []byte
	for i := 0; i < 48000; i++ {
		raw = append(raw, f32le(float32(0.5*math.Sin(2*math.Pi*440*float64(i)/48000)), 0)...)
	}
	var out []int16
	for len(raw) > 0 {
		n := min(len(raw), 1237)
		out = append(out, r.Push(raw[:n])...)
		raw = raw[n:]
	}
	if len(out) < 15990 || len(out) > 16000 {
		t.Fatalf("got %d samples, want ~16000", len(out))
	}
	// Mono is the channel average: amplitude 0.25; the box filter costs a
	// little at 440 Hz.
	peak := 0
	for _, v := range out {
		peak = max(peak, int(math.Abs(float64(v))))
	}
	if peak < 7600 || peak > 8300 {
		t.Fatalf("peak %d, want about 0.25 * 32767", peak)
	}
}

func TestResample16kInt16Passthrough(t *testing.T) {
	r := NewResampler(Format{Rate: 16000, Channels: 1, Bits: 16})
	in := []int16{0, 100, -200, 32767, -32768, 5}
	raw := make([]byte, 2*len(in))
	for i, v := range in {
		binary.LittleEndian.PutUint16(raw[2*i:], uint16(v))
	}
	out := append([]int16(nil), r.Push(raw[:5])...)
	out = append(out, r.Push(raw[5:])...)
	if len(out) < len(in)-1 {
		t.Fatalf("out %v", out)
	}
	for i := range out {
		if d := int(out[i]) - int(in[i]); d < -1 || d > 1 {
			t.Fatalf("out %v want %v", out, in)
		}
	}
	// 24-bit and upsampling decode without panicking and keep the length.
	r24 := NewResampler(Format{Rate: 8000, Channels: 1, Bits: 24})
	if n := len(r24.Push(make([]byte, 3*800))); n < 1590 || n > 1600 {
		t.Fatalf("8 kHz -> 16 kHz gave %d", n)
	}
}

func TestSegmentWriterRollsAndPads(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC)
	w := NewSegmentWriter(dir, StreamOthers, t0)
	w.segSamples = 3 * Rate // 3 s segments for the test
	block := make([]int16, Rate/10)
	for i := range block {
		block[i] = 1000
	}
	// 1 s of audio delivered on time.
	for i := 1; i <= 10; i++ {
		if err := w.Write(t0.Add(time.Duration(i)*100*time.Millisecond), block); err != nil {
			t.Fatal(err)
		}
	}
	// Nothing for 3 s (nothing played), then one block at 4.1 s.
	if err := w.Write(t0.Add(4100*time.Millisecond), block); err != nil {
		t.Fatal(err)
	}
	if got := w.Samples(); got != int64(4.1*Rate) {
		t.Fatalf("timeline %d samples, want %d", got, int(4.1*Rate))
	}
	files, err := w.Close()
	if err != nil || len(files) != 2 || filepath.Base(files[0]) != "others-000.wav" || filepath.Base(files[1]) != "others-001.wav" {
		t.Fatalf("files %v %v", files, err)
	}
	a, err := voice.ReadWAV(files[0])
	if err != nil || len(a) != 3*Rate || a[0] != 1000 || a[Rate+10] != 0 {
		t.Fatalf("segment 0: %d %v", len(a), err)
	}
	b, err := voice.ReadWAV(files[1])
	if err != nil || len(b) != int(1.1*Rate) || b[len(b)-1] != 1000 {
		t.Fatalf("segment 1: %d %v", len(b), err)
	}
	// A small lag (< 0.5 s) is not padded.
	w2 := NewSegmentWriter(t.TempDir(), StreamMe, t0)
	w2.Write(t0.Add(400*time.Millisecond), block)
	if w2.Samples() != int64(len(block)) {
		t.Fatalf("padded a small lag: %d", w2.Samples())
	}
	w2.Close()
	if files, err := NewSegmentWriter(t.TempDir(), StreamMe, t0).Close(); err != nil || len(files) != 0 {
		t.Fatalf("empty writer %v %v", files, err)
	}
}

func TestMergeOrdersByTime(t *testing.T) {
	start := time.Date(2026, 12, 1, 11, 30, 0, 0, time.Local)
	me := []voice.Piece{{Start: 2 * time.Minute, Text: "I'll take it."}, {Start: 10 * time.Second, Text: "Hi all."}}
	others := []voice.Piece{{Start: 10 * time.Second, Text: "Hello."}, {Start: time.Minute, Text: "Who owns this?"}}
	lines := Merge(start, me, others)
	got := []string{}
	for _, l := range lines {
		got = append(got, l.Who+":"+l.Text)
	}
	want := []string{"Me:Hi all.", "Others:Hello.", "Others:Who owns this?", "Me:I'll take it."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("order %v", got)
	}
	if !lines[3].At.Equal(start.Add(2 * time.Minute)) {
		t.Fatalf("time %v", lines[3].At)
	}
}

func TestTranscriptMarkdown(t *testing.T) {
	start := time.Date(2026, 12, 1, 11, 30, 0, 0, time.Local)
	md := TranscriptMarkdown("Meeting: Teams call (Tue 1 Dec, 11:30)", Merge(start, []voice.Piece{{Start: 2 * time.Minute, Text: "I'll  take\nit."}}, []voice.Piece{{Start: 0, Text: "Hello."}}))
	want := "# Meeting: Teams call (Tue 1 Dec, 11:30)\n\n[11:30] Others: Hello.\n\n[11:32] Me: I'll take it.\n"
	if md != want {
		t.Fatalf("got\n%q\nwant\n%q", md, want)
	}
}

func TestTaskText(t *testing.T) {
	start := time.Date(2026, 12, 1, 11, 30, 0, 0, time.Local)
	if s := TaskText("", start); s != "Meeting: Teams call (Tue 1 Dec, 11:30)" {
		t.Fatal(s)
	}
	if s := TaskText("  Sprint\n review ", start); s != "Meeting: Sprint review (Tue 1 Dec, 11:30)" {
		t.Fatal(s)
	}
}

func TestDescriptions(t *testing.T) {
	if d := ProgressDescription(40); d != "_Transcribing… 40%_" {
		t.Fatal(d)
	}
	d := FinalDescription("01ATT", 42*time.Minute, 128, true)
	if d != "_Transcribed · 42 min · 128 lines_\n\n[Transcript](att:01ATT)\n\n"+AINote {
		t.Fatalf("%q", d)
	}
	if d := FinalDescription("", 65*time.Minute, 0, true); d != "_No speech was transcribed · 1 h 5 min_" {
		t.Fatalf("%q", d)
	}
}

func TestTaskPrefix(t *testing.T) {
	if s := TaskPrefix("  Quarterly   review "); s != "Meeting: Quarterly review (" {
		t.Fatal(s)
	}
	if s := TaskPrefix(""); s != "Meeting: Teams call (" {
		t.Fatal(s)
	}
}
