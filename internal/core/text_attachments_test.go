package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"awesome-reminder/internal/model"
	"awesome-reminder/internal/store"
)

func TestAddTextAttachment(t *testing.T) {
	e, dir := attEnv(t)
	it := mustCapture(t, e, "a")
	md := []byte("# Meeting\n\n[11:32] Me: hello\n")
	a, err := e.c.AddTextAttachment(it.ID, md)
	if err != nil {
		t.Fatal(err)
	}
	if a.Mime != MimeMarkdown || a.Bytes != len(md) || a.UnreferencedSince == nil {
		t.Fatalf("row %+v", a)
	}
	got, err := os.ReadFile(filepath.Join(dir, a.ID+".md"))
	if err != nil || string(got) != string(md) {
		t.Fatalf("file %q %v", got, err)
	}
	if txt, err := e.c.AttachmentText(a.ID); err != nil || txt != string(md) {
		t.Fatalf("AttachmentText %q %v", txt, err)
	}
	if _, err := e.c.AddTextAttachment(it.ID, []byte{0xff, 0xfe, 'x'}); !errors.Is(err, ErrNotText) {
		t.Fatalf("invalid UTF-8: %v", err)
	}
	if _, err := e.c.AddTextAttachment("01JD0000000000000000000000", md); err == nil {
		t.Fatal("unknown item must error")
	}
	// SetDescription marks it referenced like an image.
	if _, err := e.c.SetDescription(it.ID, "[Transcript](att:"+a.ID+")"); err != nil {
		t.Fatal(err)
	}
	if g, _ := e.st.GetAttachment(a.ID); g.UnreferencedSince != nil {
		t.Fatal("linked transcript still unreferenced")
	}
	// An image is not text.
	img, err := e.c.AddAttachment(it.ID, tinyWebP(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.AttachmentText(img.ID); err == nil {
		t.Fatal("AttachmentText of an image must error")
	}
}

func TestAttachmentForSyncLocalOnly(t *testing.T) {
	e, _ := attEnv(t)
	it := mustCapture(t, e, "a")
	a, err := e.c.AddTextAttachment(it.ID, []byte("hi"))
	if err != nil {
		t.Fatal(err)
	}
	img, _ := e.c.AddAttachment(it.ID, tinyWebP(t))
	e.c.SetLocalOnly(func(m string) bool { return m == MimeMarkdown })
	if _, _, err := e.c.AttachmentForSync(a.ID); !errors.Is(err, ErrAttachmentLocalOnly) {
		t.Fatalf("local-only transcript: %v", err)
	}
	if _, data, err := e.c.AttachmentForSync(img.ID); err != nil || len(data) == 0 {
		t.Fatalf("image still syncs: %v", err)
	}
	e.c.SetLocalOnly(nil)
	if _, data, err := e.c.AttachmentForSync(a.ID); err != nil || string(data) != "hi" {
		t.Fatalf("synced transcript: %q %v", data, err)
	}
	// Requeue puts the transcript (and only it) back in the outbox.
	ob, _ := e.st.Outbox(100)
	for _, en := range ob {
		e.st.Ack(en)
	}
	if err := e.c.RequeueAttachments(MimeMarkdown); err != nil {
		t.Fatal(err)
	}
	ob, _ = e.st.Outbox(100)
	if len(ob) != 1 || ob[0].ID != a.ID || ob[0].Kind != store.OutboxAttachment {
		t.Fatalf("outbox %+v", ob)
	}
}

func TestApplyRemoteMarkdown(t *testing.T) {
	e, dir := attEnv(t)
	data := []byte("[10:00] Others: hi\n")
	sum := sha256.Sum256(data)
	at := e.now.UTC()
	a := model.Attachment{ID: "01JD00000000000000000000M1", ItemID: "01JD00000000000000000000B1", Mime: MimeMarkdown,
		SHA256: hex.EncodeToString(sum[:]), Bytes: len(data), CreatedAt: at, UpdatedAt: at, UpdatedBy: "R"}
	if ok, err := e.c.ApplyRemoteAttachment(a, data); err != nil || !ok {
		t.Fatalf("apply: %v %v", ok, err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, a.ID+".md")); err != nil || string(b) != string(data) {
		t.Fatalf("file %q %v", b, err)
	}
	bad := a
	bad.ID = "01JD00000000000000000000M2"
	bad.UpdatedAt = at.Add(time.Second)
	if _, err := e.c.ApplyRemoteAttachment(bad, []byte{0xff}); !errors.Is(err, ErrInvalidRemote) {
		t.Fatalf("invalid text: %v", err)
	}
	del := a
	del.Deleted, del.UpdatedAt = true, at.Add(time.Minute)
	if ok, err := e.c.ApplyRemoteAttachment(del, nil); err != nil || !ok {
		t.Fatalf("tombstone: %v %v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(dir, a.ID+".md")); !os.IsNotExist(err) {
		t.Fatal("tombstone left the file")
	}
}

func TestSweepRemovesMarkdownFile(t *testing.T) {
	e, dir := attEnv(t)
	it := mustCapture(t, e, "a")
	a, err := e.c.AddTextAttachment(it.ID, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(8 * 24 * time.Hour) // unreferenced for over 7 days
	if n, err := e.c.SweepAttachments(); err != nil || n != 1 {
		t.Fatalf("sweep %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(dir, a.ID+".md")); !os.IsNotExist(err) {
		t.Fatal("file left")
	}
}

func TestAddMeetingTaskKeepsTextVerbatim(t *testing.T) {
	e := newEnv(t)
	due := time.Date(2026, 12, 1, 18, 0, 0, 0, ny)
	it, err := e.c.AddMeetingTask("", "Meeting: Teams call (Mon 1 Dec, 11:30)", []string{"meeting"}, &due, "_Transcribing… 0%_")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := e.c.Item(it.ID)
	if got.Text != "Meeting: Teams call (Mon 1 Dec, 11:30)" || !reflect.DeepEqual(got.Tags, []string{"meeting"}) ||
		got.DueAt == nil || !got.DueAt.Equal(due) || got.Kind != model.KindReminder || got.Description != "_Transcribing… 0%_" {
		t.Fatalf("item %+v", got)
	}
	if _, err := e.c.AddMeetingTask("", "  ", nil, nil, ""); !errors.Is(err, ErrEmpty) {
		t.Fatalf("empty: %v", err)
	}
	td, _ := e.c.AddMeetingTask("", "x", nil, nil, "")
	if td.Kind != model.KindTodo || !reflect.DeepEqual(td.Tags, []string{"inbox"}) {
		t.Fatalf("todo %+v", td)
	}
}

func TestAddMeetingTaskIsIdempotentByID(t *testing.T) {
	e := newEnv(t)
	const id = "01JD00000000000000000000S1"
	a, err := e.c.AddMeetingTask(id, "Meeting: Teams call (Tue 1 Dec, 11:30)", []string{"meeting"}, nil, "_Transcribing… 0%_")
	if err != nil || a.ID != id {
		t.Fatalf("%+v %v", a, err)
	}
	e.c.SetDescription(id, "edited")
	b, err := e.c.AddMeetingTask(id, "Meeting: other", nil, nil, "")
	if err != nil || b.Text != a.Text || b.Description != "edited" {
		t.Fatalf("second add changed it: %+v %v", b, err)
	}
	if _, err := e.c.AddMeetingTask("s1", "x", nil, nil, ""); err == nil {
		t.Fatal("a non-ULID id was accepted")
	}
}
