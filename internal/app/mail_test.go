package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/settings"
)

// stubReader records Display calls; Poll reports Outlook as not running.
type stubReader struct{ displayed []string }

func (r *stubReader) Poll(context.Context, func(mailwatch.Conn) error) error {
	return mailwatch.ErrNotRunning
}
func (r *stubReader) Display(_ context.Context, id string) error {
	r.displayed = append(r.displayed, id)
	return nil
}

func newMailHarness(t *testing.T) (*harness, *MailService, *stubReader) {
	t.Helper()
	h := newHarness(t)
	r := &stubReader{}
	return h, newMailService(h.svc.d.Core, h.svc, r, nil), r
}

// mailReply stores an open reply from Outlook (made-up sender).
func mailReply(t *testing.T, m *MailService, key, from string) model.Item {
	t.Helper()
	it, _, err := m.c.CreateMail(mailwatch.Capture{Header: mailwatch.Header{EntryID: "EID-" + key, MessageID: key,
		Received: time.Now().Add(-26 * time.Hour), Subject: "Question", SenderName: "Ana Diaz", SenderAddr: from}}, false)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func TestMailSummaryText(t *testing.T) {
	cases := map[[2]int]string{
		{1, 0}:   "1 client email is waiting on you",
		{5, 0}:   "5 client emails are waiting on you",
		{50, 12}: "50 client emails are waiting on you (12 more not added)",
	}
	for in, want := range cases {
		if got := mailSummaryText(in[0], in[1]); got != want {
			t.Errorf("%v: %q, want %q", in, got, want)
		}
	}
}

func TestMailSummaryReplacesOld(t *testing.T) {
	h, _, _ := newMailHarness(t)
	h.svc.showMailSummary(5, 0)
	h.svc.showMailSummary(2, 0)
	cards := h.svc.PendingAlerts()
	if len(cards) != 1 || cards[0].Kind != KindMail || cards[0].Text != "2 client emails are waiting on you" || cards[0].ItemID != "" {
		t.Fatalf("cards = %+v", cards)
	}
	h.svc.DismissAlert(cards[0].Key)
	if len(h.svc.PendingAlerts()) != 0 {
		t.Fatal("dismiss")
	}
}

func TestExcludeSenderAddsRuleAndDrops(t *testing.T) {
	_, m, _ := newMailHarness(t)
	it := mailReply(t, m, "<a@shopname.com>", "sales@shopname.com")
	if err := m.ExcludeSender(it.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := m.c.Item(it.ID)
	if got.Status != model.StatusDone || got.ReplyOutcome != model.ReplyDropped {
		t.Fatalf("item %+v", got)
	}
	ms, _ := m.Settings()
	if !slices.Contains(ms.Rules, settings.MailRule{Kind: settings.MailRuleSender, Value: "sales@shopname.com"}) {
		t.Fatalf("rules %v", ms.Rules)
	}
	if err := m.ExcludeSender(it.ID); err != nil {
		t.Fatalf("again on a closed item: %v", err)
	}
	if n := len(slicesFilter(ms.Rules, settings.MailRuleSender)); n != 1 {
		t.Fatalf("rule added %d times", n)
	}
}

func slicesFilter(rules []settings.MailRule, kind string) []settings.MailRule {
	var out []settings.MailRule
	for _, r := range rules {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}

func TestSetItemProjectPublicDomain(t *testing.T) {
	_, m, _ := newMailHarness(t)
	it := mailReply(t, m, "<g@gmail.com>", "pat@gmail.com")
	if err := m.SetItemProject(it.ID, "beta"); err != nil {
		t.Fatal(err)
	}
	ms, _ := m.Settings()
	if !slices.Contains(ms.Projects, settings.MailProject{Key: "pat@gmail.com", Tag: "beta"}) {
		t.Fatalf("projects %v", ms.Projects)
	}
	got, _ := m.c.Item(it.ID)
	if !slices.Equal(got.Tags, []string{"beta"}) {
		t.Fatalf("tags %v", got.Tags)
	}
}

func TestMailActionsRejectPlainItems(t *testing.T) {
	h, m, r := newMailHarness(t)
	it, err := h.svc.Capture("call Sam")
	if err != nil {
		t.Fatal(err)
	}
	if m.ExcludeSender(it.ID) == nil || m.SetItemProject(it.ID, "x") == nil || m.OpenInOutlook(it.ID) == nil {
		t.Fatal("plain items have no email")
	}
	mi := mailReply(t, m, "<a@client-a.com>", "ana@client-a.com")
	if err := m.OpenInOutlook(mi.ID); err != nil || !slices.Equal(r.displayed, []string{"EID-<a@client-a.com>"}) {
		t.Fatalf("display %v %v", r.displayed, err)
	}
}

func TestRestoreDefaultRulesKeepsUserRules(t *testing.T) {
	_, m, _ := newMailHarness(t)
	user := settings.MailRule{Kind: settings.MailRuleDomain, Value: "sentry.io"}
	if _, err := m.SaveSettings(settings.Mail{Category: "aws-reminder", Grace: 4 * time.Hour, Rules: []settings.MailRule{user}}); err != nil {
		t.Fatal(err)
	}
	ms, err := m.RestoreDefaultRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms.Rules) != len(settings.DefaultMailRules())+1 || ms.Rules[len(ms.Rules)-1] != user {
		t.Fatalf("rules %v", ms.Rules)
	}
}

func TestPromiseSummaryCard(t *testing.T) {
	h, _, _ := newMailHarness(t)
	h.svc.showMailSummary(5, 0)
	h.svc.showPromiseSummary(1)
	h.svc.showPromiseSummary(3)
	var texts []string
	for _, c := range h.svc.PendingAlerts() {
		texts = append(texts, c.Text)
	}
	if !slices.Equal(texts, []string{"5 client emails are waiting on you", "3 promises from your recent emails"}) {
		t.Fatalf("cards %v", texts)
	}
	if promiseSummaryText(1) != "1 promise from your recent emails" {
		t.Fatal("singular")
	}
}
