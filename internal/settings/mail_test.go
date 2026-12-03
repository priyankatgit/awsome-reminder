package settings

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDefaultMailRules(t *testing.T) {
	rules := DefaultMailRules()
	has := func(kind, value string) bool {
		return slices.Contains(rules, MailRule{Kind: kind, Value: value, BuiltIn: true})
	}
	if !has(MailRuleHeaders, "") || !has(MailRuleDisplayName, "") {
		t.Fatal("missing the headers or display-name rule")
	}
	for _, v := range []string{"noreply", "donotreply", "notification", "notifications", "alert", "alerts", "mailer",
		"mailerdaemon", "postmaster", "bounce", "bounces", "system", "automated", "report", "reports", "billing",
		"invoice", "invoices", "sales", "orders", "newsletter", "marketing", "info", "support", "admin", "bot"} {
		if !has(MailRuleName, v) {
			t.Errorf("missing name part %q", v)
		}
	}
	for _, v := range []string{"alert", "weekly report", "daily report", "digest", "newsletter", "receipt",
		"invoice #", "order #", "notification", "usage summary"} {
		if !has(MailRuleSubject, v) {
			t.Errorf("missing subject words %q", v)
		}
	}
	for _, r := range rules {
		if !r.BuiltIn {
			t.Errorf("%v not marked built-in", r)
		}
	}
	m := DefaultMail()
	if m.CategoryOn || m.OutsideOn || m.Category != "aws-reminder" || m.Grace != 4*time.Hour {
		t.Fatalf("defaults = %+v", m)
	}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestMailJSONRoundTrip(t *testing.T) {
	s := Defaults("windows")
	s.Mail.CategoryOn, s.Mail.Grace = true, 2*time.Hour
	s.Mail.CompanyDomains = []string{"mycompany.test"}
	s.Mail.Rules = []MailRule{{Kind: MailRuleSender, Value: "sales@shopname.com"}}
	s.Mail.Projects = []MailProject{{Key: "client-a.com", Tag: "alpha"}}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var got Settings
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Mail.Shared().Equal(s.Mail.Shared()) || !got.Mail.CategoryOn || got.Mail.OutsideOn {
		t.Fatalf("got %+v, want %+v", got.Mail, s.Mail)
	}
}

func TestMailMissingIsDefault(t *testing.T) {
	var s Settings
	if err := json.Unmarshal([]byte(`{"hotkey":"Ctrl+Shift+Space","leadTimes":["1h0m0s"]}`), &s); err != nil {
		t.Fatal(err)
	}
	if !s.Mail.Shared().Equal(DefaultMail().Shared()) || s.Mail.CategoryOn {
		t.Fatalf("mail = %+v", s.Mail)
	}
	if err := json.Unmarshal([]byte(`{"mail":{"outsideOn":true}}`), &s); err != nil {
		t.Fatal(err)
	}
	if !s.Mail.OutsideOn || s.Mail.Category != DefaultMailCategory || len(s.Mail.Rules) != len(DefaultMailRules()) {
		t.Fatalf("partial mail = %+v", s.Mail)
	}
}

func TestMailEmptyRulesStayEmpty(t *testing.T) {
	s := Defaults("windows")
	s.Mail.Rules = []MailRule{}
	b, _ := json.Marshal(s)
	var got Settings
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Mail.Rules == nil || len(got.Mail.Rules) != 0 {
		t.Fatalf("rules = %v, want none", got.Mail.Rules)
	}
}

func TestMailValidate(t *testing.T) {
	ok := DefaultMail()
	cases := map[string]func(*Mail){
		"grace":         func(m *Mail) { m.Grace = 3 * time.Hour },
		"category":      func(m *Mail) { m.Category = "" },
		"tag":           func(m *Mail) { m.Projects = []MailProject{{Key: "client-a.com", Tag: "9x"}} },
		"kind":          func(m *Mail) { m.Rules = []MailRule{{Kind: "regex", Value: "x"}} },
		"empty value":   func(m *Mail) { m.Rules = []MailRule{{Kind: MailRuleName}} },
		"headers value": func(m *Mail) { m.Rules = []MailRule{{Kind: MailRuleHeaders, Value: "x"}} },
		"sender":        func(m *Mail) { m.Rules = []MailRule{{Kind: MailRuleSender, Value: "nobody"}} },
		"domain":        func(m *Mail) { m.CompanyDomains = []string{"not a domain"} },
		"too many": func(m *Mail) {
			m.Rules = nil
			for i := range 201 {
				m.Rules = append(m.Rules, MailRule{Kind: MailRuleName, Value: strings.Repeat("a", i+1)})
			}
		},
	}
	for name, f := range cases {
		m := ok
		f(&m)
		if m.Normalized().Validate() == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	good := ok
	good.CompanyDomains = []string{" @MyCompany.test "}
	good.Rules = []MailRule{{Kind: MailRuleSender, Value: " Sales@ShopName.com "}}
	good.Projects = []MailProject{{Key: "Client-A.com", Tag: "#Alpha"}}
	n := good.Normalized()
	if err := n.Validate(); err != nil {
		t.Fatal(err)
	}
	if n.CompanyDomains[0] != "mycompany.test" || n.Rules[0].Value != "sales@shopname.com" || n.Projects[0] != (MailProject{"client-a.com", "alpha"}) {
		t.Fatalf("normalized = %+v", n)
	}
}

func TestSharedIncludesMail(t *testing.T) {
	a := Defaults("windows")
	b := a
	b.Mail.Rules = append(slices.Clone(a.Mail.Rules), MailRule{Kind: MailRuleDomain, Value: "sentry.io"})
	if a.Shared().Equal(b.Shared()) {
		t.Fatal("a mail rule change must change the shared settings")
	}
	c := a
	c.Mail.CategoryOn, c.Mail.OutsideOn = true, true
	if !a.Shared().Equal(c.Shared()) {
		t.Fatal("the switches are per device")
	}
	d := a.WithShared(b.Shared())
	if !slices.Equal(d.Mail.Rules, b.Mail.Rules) {
		t.Fatal("WithShared must copy the mail rules")
	}
}

func TestProjectFor(t *testing.T) {
	m := DefaultMail()
	m.Projects = []MailProject{{Key: "client-a.com", Tag: "alpha"}, {Key: "pat@gmail.com", Tag: "beta"}}
	if tag, ok := m.ProjectFor("Ana@Client-A.com"); !ok || tag != "alpha" {
		t.Fatalf("domain: %q %v", tag, ok)
	}
	if tag, ok := m.ProjectFor("pat@gmail.com"); !ok || tag != "beta" {
		t.Fatalf("address: %q %v", tag, ok)
	}
	if _, ok := m.ProjectFor("sam@gmail.com"); ok {
		t.Fatal("another gmail address must not map")
	}
	if MailKeyFor("sam@gmail.com") != "sam@gmail.com" || MailKeyFor("ana@client-a.com") != "client-a.com" {
		t.Fatal("MailKeyFor")
	}
}

func TestCalendarSettings(t *testing.T) {
	d := Defaults("windows").Calendar
	if d.On || d.HeadsUp != 5*time.Minute || !d.SkipSolo || !d.MorningBrief || !d.MyDayMorning {
		t.Fatalf("defaults %+v", d)
	}
	var s Settings
	if err := json.Unmarshal([]byte(`{"calendar":{"on":true,"morningBrief":false}}`), &s); err != nil {
		t.Fatal(err)
	}
	if !s.Calendar.On || s.Calendar.MorningBrief || s.Calendar.HeadsUp != 5*time.Minute || !s.Calendar.MyDayMorning {
		t.Fatalf("partial %+v", s.Calendar)
	}
	s.Calendar.HeadsUp = 0
	b, _ := json.Marshal(s)
	var back Settings
	_ = json.Unmarshal(b, &back)
	if back.Calendar != s.Calendar {
		t.Fatalf("round trip %+v", back.Calendar)
	}
	a := Defaults("windows")
	c := a
	c.Calendar.On = true
	if !a.Shared().Equal(c.Shared()) {
		t.Fatal("the switch is per device")
	}
	c.Calendar.SkipSolo = false
	if a.Shared().Equal(c.Shared()) {
		t.Fatal("skip solo is shared")
	}
	c.Calendar.HeadsUp = 2 * time.Minute
	if c.Validate() == nil {
		t.Fatal("2 minutes is not an option")
	}
}

func TestMailChaseDefaults(t *testing.T) {
	if m := DefaultMail(); !m.ChaseOn || m.ChaseDays != 2 {
		t.Fatalf("defaults: on %v days %d", m.ChaseOn, m.ChaseDays)
	}
	var s Settings
	if err := json.Unmarshal([]byte(`{"mail":{"outsideOn":true,"promiseDays":3}}`), &s); err != nil {
		t.Fatal(err)
	}
	if !s.Mail.ChaseOn || s.Mail.ChaseDays != 2 {
		t.Fatalf("missing chase fields: on %v days %d", s.Mail.ChaseOn, s.Mail.ChaseDays)
	}
	if n := (Mail{Category: "x", Grace: 4 * time.Hour, PromiseDays: 2}).Normalized(); n.ChaseDays != 2 {
		t.Fatalf("0 days normalized to %d", n.ChaseDays)
	}
}

func TestMailChaseValidate(t *testing.T) {
	for _, d := range []int{-1, 11} {
		m := DefaultMail()
		m.ChaseDays = d
		if m.Normalized().Validate() == nil {
			t.Errorf("chase days %d: want an error", d)
		}
	}
	for _, d := range []int{1, 10} {
		m := DefaultMail()
		m.ChaseDays = d
		if err := m.Normalized().Validate(); err != nil {
			t.Errorf("chase days %d: %v", d, err)
		}
	}
}

func TestMailChaseRoundTrip(t *testing.T) {
	s := Defaults("windows")
	s.Mail.ChaseOn, s.Mail.ChaseDays = false, 5
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var got Settings
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Mail.ChaseOn || got.Mail.ChaseDays != 5 {
		t.Fatalf("round trip: on %v days %d", got.Mail.ChaseOn, got.Mail.ChaseDays)
	}
	// Per device: not part of the synced settings.
	a := Defaults("windows")
	if !a.Mail.Shared().Equal(s.Mail.Shared()) {
		t.Fatal("chase settings must not be shared")
	}
}
