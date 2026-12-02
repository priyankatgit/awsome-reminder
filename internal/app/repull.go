package app

import (
	"awesome-reminder/internal/cloudsync"
)

const metaNotesRepull = "notes_repull_done"

// metaStore is the slice of the store repullItemsOnce needs.
type metaStore interface {
	Meta(key string) (string, bool, error)
	SetMeta(key, value string) error
	DeleteMeta(key string) error
}

// repullItemsOnce clears the items pull watermarks one time so notes that an
// older build rejected as invalid are pulled again.
func repullItemsOnce(st metaStore) error {
	if v, ok, err := st.Meta(metaNotesRepull); err != nil || (ok && v == "1") {
		return err
	}
	for _, k := range cloudsync.WatermarkKeys() {
		if k == "sync_wm_items" || k == "sync_pull_at_items" {
			if err := st.DeleteMeta(k); err != nil {
				return err
			}
		}
	}
	return st.SetMeta(metaNotesRepull, "1")
}
