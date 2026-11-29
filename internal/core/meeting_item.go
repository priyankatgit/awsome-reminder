package core

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"awesome-reminder/internal/model"
	"awesome-reminder/internal/store"
)

// AddMeetingTask stores a new open item exactly as given: the text is not
// parsed (a meeting title such as "Meeting: Teams call (Mon 1 Dec, 11:30)"
// must not become a due date), the tags are used as they are (lowercase,
// no '#'), and due, when set, makes it a reminder.
//
// id names the item ("" makes a new ULID). An item that already has that
// ID is returned as it is, whatever its state, so filing the same meeting
// again after a crash never makes a second task.
func (c *Core) AddMeetingTask(id, text string, tags []string, due *time.Time, description string) (model.Item, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return model.Item{}, ErrEmpty
	}
	if id == "" {
		id = ulid.Make().String()
	} else if !attachmentIDRe.MatchString(id) {
		return model.Item{}, fmt.Errorf("meeting task id %q is not a ULID", id)
	}
	now := c.now().UTC()
	var d *time.Time
	if due != nil {
		u := due.UTC()
		d = &u
	}
	it := model.Item{
		ID: id, Kind: kindFor(d), Text: text, Tags: withInbox(append([]string(nil), tags...)),
		DueAt: d, TZ: c.loc.String(), Status: model.StatusOpen, CreatedAt: now, Description: description,
	}
	err := c.write(func() error {
		existing, err := c.st.Get(id)
		switch {
		case err == nil:
			it = existing
			return errUnchanged
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
		return c.save(&it, now)
	})
	if err != nil {
		return model.Item{}, err
	}
	return it, nil
}
