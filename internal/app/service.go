// Package app wires the domain packages into the Wails application: the
// frontend-bound Service, the windows, and the startup sequence.
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"awesome-reminder/internal/cloudsync"
	"awesome-reminder/internal/core"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/myday"
	"awesome-reminder/internal/reply"
	"awesome-reminder/internal/scheduler"
	"awesome-reminder/internal/settings"
)

// Windows is what the Service needs from the window layer.
type Windows interface {
	ShowCapture()
	HideCapture()
	ResizeCapture(height int)
	OpenList(focusItemID string)
	TakePendingFocus() string
	OpenSettings()
	// ShowAlerts creates or reuses the alert window and shows it without
	// taking keyboard focus.
	ShowAlerts()
	ResizeAlerts(height int)
	// DismissAlerts hides the alert window.
	DismissAlerts()
	// WidenList widens the open list window to minWidth (capped to the
	// screen) while the detail panel is open; RestoreListWidth undoes it.
	WidenList(minWidth int)
	RestoreListWidth()
}

// Hotkey is the subset of *hotkey.Manager the Service uses.
type Hotkey interface {
	Set(combo string) error
	Err() error
	Suspend()
	Resume() error
}

// Deps are the Service's collaborators. Export, StatusChanged and Emit may
// be nil.
type Deps struct {
	Core    *core.Core
	Windows Windows
	Hotkey  Hotkey
	// ReplyHotkey is the reply-owed hotkey's manager; nil when there is none.
	ReplyHotkey Hotkey
	Autostart   func(enabled bool) error
	Export      func()
	// StatusChanged is called after Status() may have changed (e.g. the
	// hotkey registration failed or recovered).
	StatusChanged func()
	// Emit sends an event to the frontend (EventAlertsShow).
	Emit func(name string, data any)
	// OpenURL opens a link in the system browser (OpenURL binding).
	OpenURL func(url string) error
	// Sync is the sync controller behind the Sync* bindings; nil reports
	// sync as off.
	Sync *syncController
	// Push is phone push behind the Push* bindings and the dismiss hook;
	// nil reports push as off.
	Push *pushController
	// DataDir is the data folder in use; Restart quits and relaunches the app
	// (DataFolder bindings).
	DataDir string
	Restart func()
	// Meetings is My day's calendar; nil means myday.NoMeetings (no reader).
	Meetings myday.MeetingsSource
	// BriefSummary writes the morning brief from My day's lines (the local
	// AI); nil means the brief shows the counts only.
	BriefSummary func(ctx context.Context, lines []string) (string, error)
	// Life ends when the app shuts down (nil = never): work the service
	// starts on its own, like the brief's summary, stops then.
	Life context.Context
}

// Status is app health shown in the tray tooltip and the settings window.
type Status struct {
	HotkeyErr      string `json:"hotkeyErr"`      // "" when the hotkey is registered
	ReplyHotkeyErr string `json:"replyHotkeyErr"` // "" when the reply hotkey is registered
}

// Service is bound to the frontend; its exported methods become bindings.
type Service struct {
	d      Deps
	alerts alertQueue
	briefs sync.WaitGroup // morning briefs waiting for their summary
}

// NewService creates a Service.
func NewService(d Deps) *Service {
	if d.Life == nil {
		d.Life = context.Background()
	}
	return &Service{d: d}
}

// waitBriefs joins the morning briefs still waiting for a summary; call it
// after Life is cancelled and before the store closes.
func (s *Service) waitBriefs() { s.briefs.Wait() }

// Preview parses input without saving.
func (s *Service) Preview(input string) core.Preview { return s.d.Core.Preview(input) }

// WithDue returns input with its time replaced by due.
func (s *Service) WithDue(input string, due time.Time) string {
	return s.d.Core.WithDue(input, due)
}

// Capture stores a new item parsed from input.
func (s *Service) Capture(input string) (model.Item, error) { return s.d.Core.Capture(input) }

// CaptureNote stores a new note from input (with or without "note:") and an
// optional body.
func (s *Service) CaptureNote(input, body string) (model.Item, error) {
	return s.d.Core.CaptureNote(input, body)
}

// Notes returns the open notes grouped by tag.
func (s *Service) Notes() ([]core.NoteGroup, error) { return s.d.Core.Notes() }

// CaptureReply stores a new reply owed, parsed from input like Capture, with
// who it is owed to, where it came from and the quoted message from m.
func (s *Service) CaptureReply(input string, m reply.Meta) (model.Item, error) {
	return s.d.Core.CaptureReply(input, m)
}

// DropReply closes a reply without answering it and removes its alert cards,
// like Done.
func (s *Service) DropReply(id string) error {
	if _, err := s.d.Core.DropReply(id); err != nil {
		return err
	}
	s.dropItemAlerts(id)
	return nil
}

// ChaseTomorrow moves an open "Waiting on them" item's chase time to
// tomorrow at the default time (the next working day when tomorrow is not
// one; a chase card's Tomorrow and the list's Chase tomorrow). Its alert
// cards go, like Snooze's: the chase they were about moved to tomorrow
// (even when tomorrow's chase time is the one it had).
func (s *Service) ChaseTomorrow(id string) error {
	if _, err := s.d.Core.ChaseTomorrow(id); err != nil {
		return err
	}
	s.dropItemAlerts(id)
	return nil
}

// errNoWorkDays is returned by SnoozeReplies when no working day is set.
var errNoWorkDays = errors.New("No working days are set")

// SnoozeReplies snoozes every open reply until the next working day at the
// default time, local time (the end-of-day sweep's Tomorrow), and removes
// the replies' cards and the sweep card.
func (s *Service) SnoozeReplies() error {
	st, err := s.d.Core.Settings()
	if err != nil {
		return err
	}
	r := core.SchedulerRules(st, time.Local)
	until := r.NextWorkMorning(s.d.Core.Now())
	if until.IsZero() {
		return errNoWorkDays
	}
	ids, err := s.d.Core.SnoozeRepliesUntil(until)
	snoozed := map[string]bool{}
	for _, id := range ids {
		snoozed[id] = true
	}
	if err != nil {
		// Only the cards of the replies that were snoozed go; the sweep
		// card stays for another try.
		s.removeAlerts(func(c AlertCard) bool { return snoozed[c.ItemID] }, true)
		return err
	}
	s.removeAlerts(func(c AlertCard) bool { return c.Kind == scheduler.KindSweep || snoozed[c.ItemID] }, true)
	return nil
}

// PlanAt plans a task at a time today (My day's Plan, P and drag) and drops
// its alert cards, which were for its old time. It returns the item's
// previous times for Undo (RestoreTimes).
func (s *Service) PlanAt(id string, at time.Time) (core.Times, error) {
	t, err := s.d.Core.PlanAt(id, at)
	if err != nil {
		return t, err
	}
	s.dropItemAlerts(id)
	return t, nil
}

// RestoreTimes puts items back to the times PlanAt or MoveToTomorrow
// returned (Undo) and drops their alert cards.
func (s *Service) RestoreTimes(ts []core.Times) error {
	err := s.d.Core.RestoreTimes(ts)
	for _, t := range ts {
		s.dropItemAlerts(t.ID)
	}
	return err
}

// MoveToTomorrow moves leftover tasks to the next working day (the wrap's
// button) and returns their previous times for Undo. The moved items' cards
// go; the wrap card stays, to show its own Undo.
func (s *Service) MoveToTomorrow(ids []string) ([]core.Times, error) {
	ts, err := s.d.Core.MoveToTomorrow(ids)
	for _, t := range ts {
		s.dropItemAlerts(t.ID)
	}
	return ts, err
}

// EditText returns the editable one-line form of an item.
func (s *Service) EditText(id string) (string, error) { return s.d.Core.EditText(id) }

// Update re-parses input for an existing item. If that moves its due time
// (or changes its status) the item's alert cards are removed, since a "now"
// or "missed" card would be stale.
func (s *Service) Update(id, input string) (model.Item, error) {
	return s.dropIfMoved(id, func() (model.Item, error) { return s.d.Core.Update(id, input) })
}

// dropIfMoved runs edit on item id and, like Update, removes the item's
// alert cards when the edit moved its due time or changed its status. When
// only the rule changed, the cards for the current occurrence stay but
// look-ahead cards for a later occurrence (planned from the old rule) go:
// that occurrence may not exist any more, and Done on its card would skip to
// it.
func (s *Service) dropIfMoved(id string, edit func() (model.Item, error)) (model.Item, error) {
	before, err := s.d.Core.Item(id)
	if err != nil {
		return edit() // reports the missing item
	}
	after, err := edit()
	if err != nil {
		return after, err
	}
	s.dropStaleCards(before, after)
	return after, nil
}

// dropStaleCards removes the alert cards that an edit of an item from before
// to after made stale (the rules of dropIfMoved).
func (s *Service) dropStaleCards(before, after model.Item) {
	id := after.ID
	switch {
	case !sameTime(before.DueAt, after.DueAt) || before.Status != after.Status:
		s.dropItemAlerts(id)
	case before.RRule != after.RRule && after.DueAt != nil:
		due := *after.DueAt
		s.removeAlerts(func(c AlertCard) bool { return c.ItemID == id && c.DueAt.After(due) }, true)
	}
}

// sameTime reports whether a and b are both nil or the same instant.
func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// Done completes an item (a recurring one advances instead) and removes its
// alert cards. If a card is up for a later occurrence than the item's DueAt
// (the scheduler alerts ahead for an item left un-done), that occurrence is
// completed too.
func (s *Service) Done(id string) error {
	if _, err := s.d.Core.DoneThrough(id, s.latestCardDue(id)); err != nil {
		return err
	}
	s.dropItemAlerts(id)
	return nil
}

// Reopen marks a done item open again.
func (s *Service) Reopen(id string) error { return s.d.Core.Reopen(id) }

// StopRepeating clears an item's recurrence. Look-ahead cards for a later
// occurrence go (see dropIfMoved).
func (s *Service) StopRepeating(id string) error {
	_, err := s.dropIfMoved(id, func() (model.Item, error) {
		if err := s.d.Core.StopRepeating(id); err != nil {
			return model.Item{}, err
		}
		return s.d.Core.Item(id)
	})
	return err
}

// Snooze postpones a reminder or an open reply (a nudge card's Snooze):
// "10m", "1h" or "tomorrow". Its alert cards are removed.
func (s *Service) Snooze(id, preset string) error {
	if err := s.d.Core.Snooze(id, preset); err != nil {
		return err
	}
	s.dropItemAlerts(id)
	return nil
}

// Delete tombstones an item and removes its alert cards.
func (s *Service) Delete(id string) error {
	if err := s.d.Core.Delete(id); err != nil {
		return err
	}
	s.dropItemAlerts(id)
	return nil
}

// Undelete undoes Delete, restoring the item's previous status and snooze
// (the list's Undo toast).
func (s *Service) Undelete(id string) error { return s.d.Core.Undelete(id) }

// View returns the list-window data.
func (s *Service) View() (core.View, error) { return s.d.Core.View() }

// GetSettings returns the saved settings.
func (s *Service) GetSettings() (settings.Settings, error) { return s.d.Core.Settings() }

// SaveSettings validates and saves st, then applies it: re-registers the
// hotkeys, sets autostart and triggers the export. Invalid settings return an
// error and change nothing. If a hotkey or autostart cannot be applied the
// settings stay saved, the remaining steps still run, and the error is
// returned (a hotkey error is also reported by Status). The note is for the
// user: set when the draft was stale and another computer's change to the
// shared settings was kept (see core.Core.SaveSettings).
func (s *Service) SaveSettings(st settings.Settings) (note string, err error) {
	note, err = s.d.Core.SaveSettings(st)
	if err != nil {
		return "", err
	}
	var errs []error
	capErr, replyErr := s.setHotkeys(st.Hotkey, st.ReplyHotkey)
	if capErr != nil {
		errs = append(errs, fmt.Errorf("hotkey: %w", capErr))
	}
	if replyErr != nil {
		errs = append(errs, fmt.Errorf("reply hotkey: %w", replyErr))
	}
	if s.d.StatusChanged != nil {
		s.d.StatusChanged()
	}
	if s.d.Autostart != nil {
		if err := s.d.Autostart(st.Autostart); err != nil {
			errs = append(errs, err)
		}
	}
	if s.d.Export != nil {
		s.d.Export()
	}
	err = errors.Join(errs...)
	if err != nil {
		log.Printf("settings: %v", err)
	}
	return note, err
}

// setHotkeys switches the capture and reply hotkeys to the given combos. A
// new combo may still be held by the other manager (the two were swapped,
// or one takes the other's old combo), which the OS refuses, so if either
// fails both are released and set again; Resume then puts back the old combo
// of one that still fails, as a failed Set leaves it.
func (s *Service) setHotkeys(capture, reply string) (capErr, replyErr error) {
	set := func() {
		capErr = s.d.Hotkey.Set(capture)
		if s.d.ReplyHotkey != nil {
			replyErr = s.d.ReplyHotkey.Set(reply)
		}
	}
	set()
	if s.d.ReplyHotkey == nil || (capErr == nil && replyErr == nil) {
		return capErr, replyErr
	}
	s.d.Hotkey.Suspend()
	s.d.ReplyHotkey.Suspend()
	set()
	for _, hk := range []Hotkey{s.d.Hotkey, s.d.ReplyHotkey} {
		if err := hk.Resume(); err != nil {
			log.Printf("hotkey resume: %v", err)
		}
	}
	return capErr, replyErr
}

// Status reports app health.
func (s *Service) Status() Status {
	var st Status
	if err := s.d.Hotkey.Err(); err != nil {
		st.HotkeyErr = err.Error()
	}
	if s.d.ReplyHotkey != nil {
		if err := s.d.ReplyHotkey.Err(); err != nil {
			st.ReplyHotkeyErr = err.Error()
		}
	}
	return st
}

// HideCapture hides the capture window.
func (s *Service) HideCapture() { s.d.Windows.HideCapture() }

// ResizeCapture sets the capture window's height (CSS pixels) to fit its
// content.
func (s *Service) ResizeCapture(height int) { s.d.Windows.ResizeCapture(height) }

// OpenList shows the list window, focusing focusItemID if not "".
func (s *Service) OpenList(focusItemID string) { s.d.Windows.OpenList(focusItemID) }

// TakePendingFocus returns the item ID the list window should scroll to
// ("" if none) and clears it. The list page calls it when it has loaded and
// whenever it receives EventListFocus.
func (s *Service) TakePendingFocus() string { return s.d.Windows.TakePendingFocus() }

// OpenSettings shows the settings window.
func (s *Service) OpenSettings() { s.d.Windows.OpenSettings() }

// SetHotkeyRecording releases both global hotkeys while the settings window
// records a new combo (so pressing a current combo reaches the recorder
// instead of opening the capture box) and registers them again afterwards.
func (s *Service) SetHotkeyRecording(on bool) {
	hks := []Hotkey{s.d.Hotkey}
	if s.d.ReplyHotkey != nil {
		hks = append(hks, s.d.ReplyHotkey)
	}
	if on {
		for _, hk := range hks {
			hk.Suspend()
		}
		return
	}
	for _, hk := range hks {
		if err := hk.Resume(); err != nil {
			log.Printf("hotkey resume: %v", err)
		}
	}
	if s.d.StatusChanged != nil {
		s.d.StatusChanged()
	}
}

// SetText replaces an item's text verbatim (no re-parse).
func (s *Service) SetText(id, text string) (model.Item, error) { return s.d.Core.SetText(id, text) }

// SetPriority sets an item's priority: "", "low", "medium" or "high".
func (s *Service) SetPriority(id, p string) (model.Item, error) {
	return s.d.Core.SetPriority(id, p)
}

// SetDue sets or (nil) clears an item's due time. Like Update, moving the
// due time removes the item's alert cards.
func (s *Service) SetDue(id string, due *time.Time) (model.Item, error) {
	return s.dropIfMoved(id, func() (model.Item, error) { return s.d.Core.SetDue(id, due) })
}

// SetRepeat sets an item's recurrence: "none", "daily", "weekdays" or
// "weekly". It keeps the due time today; it shares Update's card rule so a
// future change that moves the due time drops stale cards.
func (s *Service) SetRepeat(id, repeat string) (model.Item, error) {
	return s.dropIfMoved(id, func() (model.Item, error) { return s.d.Core.SetRepeat(id, repeat) })
}

// MoveInTag moves an item dragged from the fromTag section to the toTag
// section and stores the target section's order (item IDs top to bottom).
func (s *Service) MoveInTag(id, fromTag, toTag string, order []string) error {
	return s.d.Core.MoveInTag(id, fromTag, toTag, order)
}

// SetTags replaces an item's tags.
func (s *Service) SetTags(id string, tags []string) (model.Item, error) {
	return s.d.Core.SetTags(id, tags)
}

// SetOwedTo sets who a reply is owed to (trimmed; empty is nobody).
func (s *Service) SetOwedTo(id, person string) (model.Item, error) {
	return s.d.Core.SetOwedTo(id, person)
}

// SetDescription saves an item's Markdown description.
func (s *Service) SetDescription(id, md string) (model.Item, error) {
	return s.d.Core.SetDescription(id, md)
}

// AddAttachment stores a WebP image for an item.
func (s *Service) AddAttachment(itemID string, data []byte) (model.Attachment, error) {
	return s.d.Core.AddAttachment(itemID, data)
}

// ItemDetail returns an item with its attachments.
func (s *Service) ItemDetail(id string) (core.Detail, error) { return s.d.Core.ItemDetail(id) }

// WidenList widens the list window for the detail panel.
func (s *Service) WidenList(minWidth int) { s.d.Windows.WidenList(minWidth) }

// RestoreListWidth undoes WidenList.
func (s *Service) RestoreListWidth() { s.d.Windows.RestoreListWidth() }

// OpenURL opens a link in the system browser. Only http, https and mailto
// links are allowed.
func (s *Service) OpenURL(url string) error {
	if !allowedLink(url) {
		return errors.New("unsupported link")
	}
	return s.d.OpenURL(url)
}

func allowedLink(url string) bool {
	l := strings.ToLower(url)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "mailto:")
}

// errSyncUnavailable is returned by SyncConnect when the app runs without a
// sync controller.
var errSyncUnavailable = errors.New("Sync isn't available.")

// SyncConnect checks and saves an Atlas connection string and starts sync. It
// returns without waiting for the first sync; progress arrives as
// EventSyncStatus. The error text is user-facing and never holds the string.
func (s *Service) SyncConnect(uri string) (cloudsync.Status, error) {
	if s.d.Sync == nil {
		return offStatus(""), errSyncUnavailable
	}
	return s.d.Sync.Connect(context.Background(), uri)
}

// SyncDisconnect stops sync and forgets the connection string; local data
// stays.
func (s *Service) SyncDisconnect() error {
	if s.d.Sync == nil {
		return nil
	}
	return s.d.Sync.Disconnect()
}

// SyncStatus returns the sync status (state off when not connected).
func (s *Service) SyncStatus() cloudsync.Status {
	if s.d.Sync == nil {
		return offStatus("")
	}
	return s.d.Sync.Status()
}

// SyncNow syncs at once ("Sync now").
func (s *Service) SyncNow() {
	if s.d.Sync != nil {
		s.d.Sync.SyncNow()
	}
}

// SyncInfo describes the connection for Settings.
func (s *Service) SyncInfo() SyncInfo {
	if s.d.Sync == nil {
		return SyncInfo{AttachmentBytes: -1}
	}
	return s.d.Sync.Info(context.Background())
}
