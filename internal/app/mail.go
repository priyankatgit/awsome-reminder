package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/settings"
)

// EventMailStatus carries mailwatch.Status whenever it changes.
const EventMailStatus = "mail:status"

// KindMail is the alert kind of the client email summary card.
const KindMail = "mail"

// displayTimeout bounds Open in Outlook.
const displayTimeout = 10 * time.Second

func init() {
	application.RegisterEvent[mailwatch.Status](EventMailStatus)
}

// MailService is the client email watch (Outlook) behind Settings' "Client
// emails I haven't answered" and the item actions, bound to the frontend
// next to Service.
type MailService struct {
	c   *core.Core
	w   *mailwatch.Watcher
	svc *Service
	wg  sync.WaitGroup
}

// newMailService wires a watcher to the core and the alert window.
func newMailService(c *core.Core, svc *Service, r mailwatch.Reader, emit func(string, any)) *MailService {
	m := &MailService{c: c, svc: svc}
	m.w = mailwatch.New(mailwatch.Deps{
		Reader: r, Items: c, Settings: c.Settings, GetMeta: c.SyncMeta, SetMeta: c.SetSyncMeta,
		Now: c.Now, Loc: time.Local, DeviceID: c.DeviceID(),
		// Off the watcher's goroutine, like showAlerts.
		OnSummary:  func(n, over int) { go svc.showMailSummary(n, over) },
		OnClosed:   func(id string) { go svc.dropItemAlerts(id) },
		OnPromises: func(n int) { go svc.showPromiseSummary(n) },
		OnStatus: func(s mailwatch.Status) {
			if emit != nil {
				emit(EventMailStatus, s)
			}
		},
	})
	return m
}

// start runs the watcher until ctx ends; wait joins it.
func (m *MailService) start(ctx context.Context) {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.w.Run(ctx)
	}()
}

func (m *MailService) wait() { m.wg.Wait() }

// Supported reports whether this computer can read classic Outlook
// (Windows only); Settings hides the section elsewhere.
func (m *MailService) Supported() bool { return runtime.GOOS == "windows" }

// Status is the watcher's state for Settings' status line, the "What was
// excluded" list and the unmapped domains.
func (m *MailService) Status() mailwatch.Status { return m.w.Status() }

// Settings returns the client email watch settings.
func (m *MailService) Settings() (settings.Mail, error) {
	s, err := m.c.Settings()
	return s.Mail, err
}

// SaveSettings replaces the client email watch settings (normalized and
// validated) and polls at once.
func (m *MailService) SaveSettings(next settings.Mail) (settings.Mail, error) {
	out, err := m.c.SaveMailSettings(func(cur *settings.Mail) { *cur = next })
	if err != nil {
		return settings.Mail{}, err
	}
	m.w.Kick()
	return out, nil
}

// RestoreDefaultRules brings back every built-in exclude rule, keeping the
// user's own ones after them.
func (m *MailService) RestoreDefaultRules() (settings.Mail, error) {
	out, err := m.c.SaveMailSettings(func(cur *settings.Mail) { cur.Rules = withDefaultRules(cur.Rules) })
	if err != nil {
		return settings.Mail{}, err
	}
	m.w.Kick()
	return out, nil
}

func withDefaultRules(rules []settings.MailRule) []settings.MailRule {
	out := settings.DefaultMailRules()
	for _, r := range rules {
		if !r.BuiltIn && !slices.ContainsFunc(out, func(o settings.MailRule) bool { return o.Kind == r.Kind && o.Value == r.Value }) {
			out = append(out, r)
		}
	}
	return out
}

// SetProject maps a client domain (or an address at a public mail domain)
// to a tag and tags that sender's open replies with it.
func (m *MailService) SetProject(key, tag string) error { return m.c.SetMailProject(key, tag) }

// errNotMail is returned for an item that did not come from Outlook.
var errNotMail = errors.New("This item didn't come from an Outlook email")

// SetItemProject maps the item's sender to a tag (Set project…).
func (m *MailService) SetItemProject(itemID, tag string) error {
	it, err := m.c.Item(itemID)
	if err != nil {
		return err
	}
	if it.MailKey == "" || it.MailFrom == "" {
		return errNotMail
	}
	return m.c.SetMailProject(settings.MailKeyFor(it.MailFrom), tag)
}

// ExcludeSender adds a sender address rule for the item's sender (it applies
// to the outside-company source; a category email still counts) and closes
// the item as No reply needed.
func (m *MailService) ExcludeSender(itemID string) error {
	it, err := m.c.Item(itemID)
	if err != nil {
		return err
	}
	if it.MailKey == "" || it.MailFrom == "" {
		return errNotMail
	}
	rule := settings.MailRule{Kind: settings.MailRuleSender, Value: it.MailFrom}
	if _, err := m.c.SaveMailSettings(func(cur *settings.Mail) {
		if !slices.Contains(cur.Rules, rule) {
			cur.Rules = append(cur.Rules, rule)
		}
	}); err != nil {
		return err
	}
	if err := m.svc.DropReply(itemID); err != nil && !errors.Is(err, core.ErrReplyClosed) {
		return err
	}
	return nil
}

// OpenInOutlook shows the item's email in Outlook (only on the user's click).
func (m *MailService) OpenInOutlook(itemID string) error {
	it, err := m.c.Item(itemID)
	if err != nil {
		return err
	}
	if it.MailKey == "" {
		return errNotMail
	}
	ctx, cancel := context.WithTimeout(context.Background(), displayTimeout)
	defer cancel()
	err = m.w.Display(ctx, it.MailEntryID)
	switch {
	case errors.Is(err, mailwatch.ErrNotRunning):
		return errors.New("Open Outlook (classic) first")
	case err != nil:
		log.Printf("mailwatch: open in Outlook failed")
		return err
	}
	return nil
}

// mailSummaryText is the summary card's line.
func mailSummaryText(n, over int) string {
	s := fmt.Sprintf("%d client emails are waiting on you", n)
	if n == 1 {
		s = "1 client email is waiting on you"
	}
	if over > 0 {
		s += fmt.Sprintf(" (%d more not added)", over)
	}
	return s
}

// promiseSummaryText is the promise summary card's line.
func promiseSummaryText(n int) string {
	if n == 1 {
		return "1 promise from your recent emails"
	}
	return fmt.Sprintf("%d promises from your recent emails", n)
}

// showPromiseSummary shows the one card of a quiet promise scan (the same
// card kind and slot as the client email summary: Open list).
func (s *Service) showPromiseSummary(n int) {
	now := time.Now()
	if s.d.Core != nil {
		now = s.d.Core.Now()
	}
	c := AlertCard{Key: fmt.Sprintf("mail|promises|%d", now.UnixMilli()), Kind: KindMail, Text: promiseSummaryText(n),
		DueAt: now, Tags: []string{}, People: []string{}}
	q := &s.alerts
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cards = slices.DeleteFunc(q.cards, func(o AlertCard) bool { return o.Kind == KindMail && strings.HasPrefix(o.Key, "mail|promises|") })
	q.cards = append(q.cards, c)
	s.d.Windows.ShowAlerts()
	s.emitAlertsLocked()
}

// showMailSummary shows the one card of a quiet poll. It replaces an older
// summary card, so the queue never holds two.
func (s *Service) showMailSummary(n, over int) {
	now := time.Now()
	if s.d.Core != nil {
		now = s.d.Core.Now()
	}
	c := AlertCard{Key: fmt.Sprintf("mail|%d", now.UnixMilli()), Kind: KindMail, Text: mailSummaryText(n, over),
		DueAt: now, Tags: []string{}, People: []string{}}
	q := &s.alerts
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cards = slices.DeleteFunc(q.cards, func(o AlertCard) bool { return o.Kind == KindMail && !strings.HasPrefix(o.Key, "mail|promises|") })
	q.cards = append(q.cards, c)
	s.d.Windows.ShowAlerts()
	s.emitAlertsLocked()
}
