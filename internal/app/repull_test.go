package app

import "testing"

type fakeMeta map[string]string

func (m fakeMeta) Meta(k string) (string, bool, error) { v, ok := m[k]; return v, ok, nil }
func (m fakeMeta) SetMeta(k, v string) error           { m[k] = v; return nil }
func (m fakeMeta) DeleteMeta(k string) error           { delete(m, k); return nil }

func TestRepullItemsOnce(t *testing.T) {
	m := fakeMeta{"sync_wm_items": "x", "sync_pull_at_items": "y", "sync_wm_attachments": "keep"}
	if err := repullItemsOnce(m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["sync_wm_items"]; ok {
		t.Error("items watermark kept")
	}
	if _, ok := m["sync_pull_at_items"]; ok {
		t.Error("items pull start kept")
	}
	if m["sync_wm_attachments"] != "keep" || m["notes_repull_done"] != "1" {
		t.Errorf("meta = %v", m)
	}
	m["sync_wm_items"] = "z"
	if err := repullItemsOnce(m); err != nil {
		t.Fatal(err)
	}
	if m["sync_wm_items"] != "z" {
		t.Error("second call cleared the watermark")
	}
}
