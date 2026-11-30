package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"awesome-reminder/internal/model"
)

func mailItem(id, key string, status model.Status) model.Item {
	now := time.UnixMilli(1_700_000_000_000).UTC()
	return model.Item{ID: id, Kind: model.KindTodo, Text: "Reply to Ana: Hello", Tags: []string{"inbox"}, TZ: "UTC",
		Status: status, CreatedAt: now, UpdatedAt: now, UpdatedBy: "dev", Reply: true, OwedTo: "Ana", Source: "Outlook",
		MailKey: key, MailEntryID: "EID-" + id, MailConversation: "CONV", MailFrom: "ana@client-a.com", MailByCategory: true,
		MailKind: "promise", MailTo: []string{"ana@client-a.com", "sam@client-a.com"}, MailWroteSince: &now}
}

func TestMailFieldsRoundTrip(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	it := mailItem("01JD0000000000000000000001", "<abc@client-a.com>", model.StatusOpen)
	if err := s.Put(it); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(it.ID)
	if err != nil || got.MailKey != it.MailKey || got.MailEntryID != it.MailEntryID || got.MailConversation != "CONV" ||
		got.MailFrom != "ana@client-a.com" || !got.MailByCategory || got.MailKind != "promise" || len(got.MailTo) != 2 ||
		got.MailWroteSince == nil || !got.MailWroteSince.Equal(*it.MailWroteSince) {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestFindByMailKeyAndListOpenMail(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	open := mailItem("01JD0000000000000000000001", "k1", model.StatusOpen)
	done := mailItem("01JD0000000000000000000002", "k2", model.StatusDone)
	plain := mailItem("01JD0000000000000000000003", "", model.StatusOpen)
	for _, it := range []model.Item{open, done, plain} {
		if err := s.Put(it); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.FindByMailKey("k2"); err != nil || got.ID != done.ID {
		t.Fatalf("done item: %v %v", got.ID, err)
	}
	if _, err := s.FindByMailKey(""); !errors.Is(err, ErrNotFound) {
		t.Fatal("empty key must not match items without one")
	}
	if _, err := s.FindByMailKey("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing key")
	}
	list, err := s.ListOpenMail()
	if err != nil || len(list) != 1 || list[0].ID != open.ID {
		t.Fatalf("ListOpenMail = %v %v", list, err)
	}
}

func TestMigrateV5ToV6(t *testing.T) {
	p := filepath.Join(t.TempDir(), "v5.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	stmts := append([]string{}, migrations[:5]...)
	stmts = append(stmts,
		`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`INSERT INTO meta VALUES('schema_version','5')`,
		`INSERT INTO items(id,kind,text,tags_json,tz,rrule,status,created_at,updated_at,updated_by,reply,owed_to,source)
		 VALUES('A','todo','one','["a"]','UTC','','open',1000,2000,'dev',1,'Sam','Teams')`)
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, err := s.Get("A")
	if err != nil || !a.Reply || a.OwedTo != "Sam" || a.MailKey != "" || a.MailByCategory {
		t.Fatalf("A=%+v err=%v", a, err)
	}
	list, err := s.ListOpenMail()
	if err != nil || len(list) != 0 {
		t.Fatalf("old items are not mail items: %v %v", list, err)
	}
}
