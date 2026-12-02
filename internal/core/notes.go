package core

import (
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"awesome-reminder/internal/model"
	"awesome-reminder/internal/parser"
)

// ErrNotATask is returned when a task operation (done, snooze, due, repeat,
// priority) is applied to a note.
var ErrNotATask = errors.New("not a task")

var noteRe = regexp.MustCompile(`(?i)^\s*note:\s*`)

// NoteLine strips the "note:" prefix from input. ok is false when input is
// not a note line.
func NoteLine(input string) (rest string, ok bool) {
	loc := noteRe.FindStringIndex(input)
	if loc == nil {
		return input, false
	}
	return input[loc[1]:], true
}

// NoteGroup is the open notes carrying one tag.
type NoteGroup struct {
	Tag   string       `json:"tag"`
	Notes []model.Item `json:"notes"`
}

// CaptureNote stores a new note. input may carry the "note:" prefix; its
// title and #tags come from parser.SplitTags (no date or priority parsing).
// body becomes the description. A new note has no attachments, so there is
// nothing to reference-track yet.
func (c *Core) CaptureNote(input, body string) (model.Item, error) {
	rest, _ := NoteLine(input)
	text, tags := parser.SplitTags(rest)
	if text == "" {
		return model.Item{}, ErrEmpty
	}
	now := c.now().UTC()
	it := model.Item{
		ID: ulid.Make().String(), Kind: model.KindNote, Text: text, Tags: withInbox(tags),
		Description: body, TZ: c.loc.String(), Status: model.StatusOpen, CreatedAt: now,
	}
	if err := c.write(func() error { return c.save(&it, now) }); err != nil {
		return model.Item{}, err
	}
	return it, nil
}

// Notes returns the open notes grouped by tag: "inbox" first, then tags
// A to Z. Within a group notes sort by title, case-insensitively, ties by
// creation. A note with several tags is in each group. Never nil.
func (c *Core) Notes() ([]NoteGroup, error) {
	notes, err := c.st.ListNotes()
	if err != nil {
		return nil, err
	}
	sort.SliceStable(notes, func(i, j int) bool {
		return strings.ToLower(notes[i].Text) < strings.ToLower(notes[j].Text)
	})
	byTag := map[string][]model.Item{}
	for _, n := range notes {
		for _, t := range withInbox(n.Tags) {
			byTag[t] = append(byTag[t], n)
		}
	}
	tags := make([]string, 0, len(byTag))
	for t := range byTag {
		tags = append(tags, t)
	}
	sort.Slice(tags, func(i, j int) bool {
		if (tags[i] == inboxTag) != (tags[j] == inboxTag) {
			return tags[i] == inboxTag
		}
		return tags[i] < tags[j]
	})
	groups := make([]NoteGroup, 0, len(tags))
	for _, t := range tags {
		groups = append(groups, NoteGroup{Tag: t, Notes: byTag[t]})
	}
	return groups, nil
}

// notePreview is Preview for a note line.
func notePreview(rest string) Preview {
	text, tags := parser.SplitTags(rest)
	return Preview{Kind: model.KindNote, Text: text, Tags: withInbox(tags), Alerts: []string{}, Warnings: []string{}}
}

// updateNote re-reads only the title and tags of a note from input (a leading
// "note:" is dropped). The kind never changes. Dates are not parsed.
func (c *Core) updateNote(id, input string) (model.Item, error) {
	rest, _ := NoteLine(input)
	text, tags := parser.SplitTags(rest)
	if text == "" {
		return model.Item{}, ErrEmpty
	}
	return c.mutate(id, func(it *model.Item, _ time.Time) error {
		if it.Kind != model.KindNote {
			return ErrNotATask
		}
		it.Text, it.Tags = text, withInbox(tags)
		return nil
	})
}
