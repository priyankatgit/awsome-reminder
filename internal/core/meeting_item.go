package core

import (
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"awesome-reminder/internal/model"
)

// AddMeetingTask stores a new open item exactly as given: the text is not
// parsed (a meeting title such as "Meeting: Teams call (Mon 1 Dec, 11:30)"
// must not become a due date), the tags are used as they are (lowercase,
// no '#'), and due, when set, makes it a reminder.
func (c *Core) AddMeetingTask(text string, tags []string, due *time.Time, description string) (model.Item, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return model.Item{}, ErrEmpty
	}
	now := c.now().UTC()
	var d *time.Time
	if due != nil {
		u := due.UTC()
		d = &u
	}
	it := model.Item{
		ID: ulid.Make().String(), Kind: kindFor(d), Text: text, Tags: withInbox(append([]string(nil), tags...)),
		DueAt: d, TZ: c.loc.String(), Status: model.StatusOpen, CreatedAt: now, Description: description,
	}
	if err := c.write(func() error { return c.save(&it, now) }); err != nil {
		return model.Item{}, err
	}
	return it, nil
}
