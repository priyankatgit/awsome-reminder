package mailwatch

import (
	"slices"
	"testing"
	"time"

	"awesome-reminder/internal/settings"
)

// All fixtures are made up: client-a.com, shopname.com, mycompany.test.
const me = "me@mycompany.test"

var (
	loc = time.UTC
	// Monday 2 Nov 2026, 10:00 UTC.
	mon10 = time.Date(2026, 11, 2, 10, 0, 0, 0, loc)
)

func testSettings() settings.Settings {
	s := settings.Defaults("windows")
	s.Mail.CategoryOn, s.Mail.OutsideOn = true, true
	return s
}

func cfg(mod ...func(*settings.Settings)) Config {
	s := testSettings()
	for _, f := range mod {
		f(&s)
	}
	return NewConfig(s, []string{me}, loc)
}

type fixture struct {
	name    string
	h       Header
	d       Details
	sent    bool // a reply already sent in the conversation
	owed    bool
	byCat   bool
	ruleHit string // the Kind of the rule that excluded it from the outside source, if any
}

const listHeaders = "Received: from x\r\nList-Unsubscribe: <mailto:u@sentry.io>\r\nList-Id: weekly <weekly.sentry.io>\r\nPrecedence: bulk\r\n"

func fixtures() []fixture {
	recv := time.Date(2026, 10, 30, 11, 0, 0, 0, loc) // Friday 11:00, owed Friday 15:00
	to := []string{me}
	return []fixture{
		{name: "client-system alert", h: Header{Subject: "Alert: disk usage 90% on prod", SenderName: "Monitoring", SenderAddr: "alerts@client-a.com", Received: recv},
			d: Details{To: to}, ruleHit: settings.MailRuleName},
		{name: "sentry weekly report", h: Header{Subject: "Weekly report for your organization", SenderName: "Sentry", SenderAddr: "noreply@md.getsentry.com", Received: recv},
			d: Details{To: to, Headers: listHeaders}, ruleHit: settings.MailRuleHeaders},
		{name: "vercel usage summary", h: Header{Subject: "Your monthly usage summary", SenderName: "Vercel Team", SenderAddr: "team@vercel.com", Received: recv},
			d: Details{To: to}, ruleHit: settings.MailRuleSubject},
		{name: "shop newsletter", h: Header{Subject: "New arrivals this week", SenderName: "ShopName", SenderAddr: "hello@shopname.com", Received: recv},
			d: Details{To: to}, ruleHit: settings.MailRuleDisplayName},
		{name: "list mail with headers only", h: Header{Subject: "Community update", SenderName: "Kai Lee", SenderAddr: "kai@lists.example.org", Received: recv},
			d: Details{To: to, Headers: "Auto-Submitted: auto-generated\r\n"}, ruleHit: settings.MailRuleHeaders},
		{name: "real client email", h: Header{Subject: "Re: invoice layout", SenderName: "Ana Diaz", SenderAddr: "ana@client-a.com", Received: recv},
			d: Details{To: to}, owed: true},
		{name: "real client uppercase", h: Header{Subject: "Question about the release", SenderName: "Ana Diaz", SenderAddr: "Ana@Client-A.com", Received: recv},
			d: Details{To: []string{"ME@MyCompany.test"}}, owed: true},
		{name: "only in cc", h: Header{Subject: "Plan for next week", SenderName: "Ana Diaz", SenderAddr: "ana@client-a.com", Received: recv},
			d: Details{To: []string{"boss@mycompany.test"}, CC: to}},
		{name: "reply already sent", h: Header{Subject: "Can you check this?", SenderName: "Ana Diaz", SenderAddr: "ana@client-a.com", Received: recv, ConversationID: "C1"},
			d: Details{To: to}, sent: true},
		{name: "category email from an excluded sender", h: Header{Subject: "Alert: please review", SenderName: "Client A", SenderAddr: "noreply@client-a.com", Received: recv, Categories: []string{"aws-reminder"}},
			d: Details{To: to}, owed: true, byCat: true, ruleHit: settings.MailRuleName},
		{name: "replied from any client (last verb)", h: Header{Subject: "Can you check this?", SenderName: "Ana Diaz", SenderAddr: "ana@client-a.com", Received: recv, Replied: true},
			d: Details{To: to}},
		{name: "colleague", h: Header{Subject: "Lunch?", SenderName: "Boss", SenderAddr: "boss@mycompany.test", Received: recv},
			d: Details{To: to}},
		{name: "exchange sender resolved in details", h: Header{Subject: "Contract draft", SenderName: "Ana Diaz", Received: recv},
			d: Details{SenderAddr: "ana@client-a.com", To: to}, owed: true},
		{name: "abbott is not a bot", h: Header{Subject: "Quick question", SenderName: "Sam Abbott", SenderAddr: "abbott@client-a.com", Received: recv},
			d: Details{To: to}, owed: true},
		{name: "subject rule skips replies", h: Header{Subject: "RE: Alert on staging", SenderName: "Ana Diaz", SenderAddr: "ana@client-a.com", Received: recv},
			d: Details{To: to}, owed: true},
	}
}

func TestDecideFixtures(t *testing.T) {
	c := cfg()
	for _, f := range fixtures() {
		sent := func(conv string, after time.Time) bool { return f.sent && conv == f.h.ConversationID }
		v := c.Decide(f.h, f.d, sent, mon10)
		if v.Owed != f.owed || v.ByCategoryOnly != f.byCat {
			t.Errorf("%s: owed=%v byCat=%v, want %v %v", f.name, v.Owed, v.ByCategoryOnly, f.owed, f.byCat)
		}
		got := ""
		if v.ExcludedBy != nil {
			got = v.ExcludedBy.Kind
		}
		if got != f.ruleHit {
			t.Errorf("%s: excluded by %q, want %q", f.name, got, f.ruleHit)
		}
	}
}

func TestPrefilterAgreesWithDecide(t *testing.T) {
	c := cfg()
	for _, f := range fixtures() {
		byCat, outside, _ := c.Prefilter(f.h)
		if f.owed && !byCat && !outside {
			t.Errorf("%s: prefilter dropped an owed email", f.name)
		}
	}
	// An empty table address is always a candidate.
	if _, outside, _ := c.Prefilter(Header{SenderName: "Ana Diaz"}); !outside {
		t.Fatal("an Exchange sender must stay a candidate")
	}
}

func TestDecideGrace(t *testing.T) {
	c := cfg()
	h := Header{Subject: "Hello", SenderName: "Ana Diaz", SenderAddr: "ana@client-a.com", Received: mon10}
	d := Details{To: []string{me}}
	if v := c.Decide(h, d, nil, mon10.Add(3*time.Hour)); v.Owed || !v.Client {
		t.Fatalf("within grace: %+v", v)
	}
	v := c.Decide(h, d, nil, mon10.Add(4*time.Hour))
	if !v.Owed || !v.At.Equal(mon10.Add(4*time.Hour)) {
		t.Fatalf("after grace: %+v", v)
	}
	c2 := cfg(func(s *settings.Settings) { s.Mail.Grace = time.Hour })
	if v := c2.Decide(h, d, nil, mon10.Add(time.Hour)); !v.Owed {
		t.Fatal("1 h grace")
	}
}

// A tagged email is a deliberate "remind me": owed as soon as it arrives,
// outside working hours too, and also when the user is only in Cc. The
// grace period still applies to untagged mail from outside the company.
func TestDecideCategorySkipsGrace(t *testing.T) {
	c := cfg()
	night := time.Date(2026, 11, 30, 23, 3, 0, 0, loc) // a Monday, after the working day
	h := Header{Subject: "Next plan", SenderName: "Ana Diaz", SenderAddr: "ana@client-a.com", Received: night, Categories: []string{"aws-reminder"}}
	if v := c.Decide(h, Details{To: []string{me}}, nil, night.Add(time.Minute)); !v.Owed || !v.At.Equal(night) {
		t.Fatalf("tagged: %+v", v)
	}
	if v := c.Decide(h, Details{To: []string{"someone@else.com"}, CC: []string{me}}, nil, night.Add(time.Minute)); !v.Owed {
		t.Fatalf("tagged, me in Cc only: %+v", v)
	}
	if v := c.Decide(h, Details{To: []string{me}}, func(string, time.Time) bool { return true }, night.Add(time.Minute)); v.Owed {
		t.Fatalf("tagged but already answered: %+v", v)
	}
	untagged := h
	untagged.Categories = nil
	if v := c.Decide(untagged, Details{To: []string{me}}, nil, night.Add(time.Minute)); v.Owed || !v.Client {
		t.Fatalf("untagged keeps the grace period: %+v", v)
	}
}

func TestSourcesSwitchSeparately(t *testing.T) {
	client := Header{Subject: "Hello", SenderName: "Ana Diaz", SenderAddr: "ana@client-a.com", Received: time.Date(2026, 10, 30, 11, 0, 0, 0, loc)}
	tagged := client
	tagged.Categories = []string{"AWS-Reminder"}
	d := Details{To: []string{me}}
	catOnly := cfg(func(s *settings.Settings) { s.Mail.OutsideOn = false })
	if catOnly.Decide(client, d, nil, mon10).Owed {
		t.Fatal("category source only: an untagged email is not a client email")
	}
	if v := catOnly.Decide(tagged, d, nil, mon10); !v.Owed || !v.ByCategoryOnly {
		t.Fatalf("category source: %+v", v)
	}
	outOnly := cfg(func(s *settings.Settings) { s.Mail.CategoryOn = false })
	if v := outOnly.Decide(tagged, d, nil, mon10); !v.Owed || v.ByCategoryOnly {
		t.Fatalf("outside source: %+v", v)
	}
	renamed := cfg(func(s *settings.Settings) { s.Mail.OutsideOn = false; s.Mail.Category = "clients" })
	if renamed.Decide(tagged, d, nil, mon10).Owed {
		t.Fatal("a renamed category must not match the old name")
	}
}

func TestRulesAddRemove(t *testing.T) {
	d := Details{To: []string{me}}
	recv := time.Date(2026, 10, 30, 11, 0, 0, 0, loc)
	cases := []struct {
		rule settings.MailRule
		h    Header
		d    Details
	}{
		{settings.MailRule{Kind: settings.MailRuleSender, Value: "ana@client-a.com"}, Header{Subject: "Hi", SenderName: "Ana Diaz", SenderAddr: "ana@client-a.com"}, d},
		{settings.MailRule{Kind: settings.MailRuleName, Value: "ana"}, Header{Subject: "Hi", SenderName: "Ana Diaz", SenderAddr: "ana.d@client-a.com"}, d},
		{settings.MailRule{Kind: settings.MailRuleDomain, Value: "client-a.com"}, Header{Subject: "Hi", SenderName: "Ana Diaz", SenderAddr: "ana@eu.client-a.com"}, d},
		{settings.MailRule{Kind: settings.MailRuleSubject, Value: "status"}, Header{Subject: "Status: all green", SenderName: "Ana Diaz", SenderAddr: "ana@client-a.com"}, d},
		{settings.MailRule{Kind: settings.MailRuleHeaders}, Header{Subject: "Hi", SenderName: "Ana Diaz", SenderAddr: "ana@client-a.com"}, Details{To: []string{me}, Headers: "Precedence: list\r\n"}},
		{settings.MailRule{Kind: settings.MailRuleDisplayName}, Header{Subject: "Hi", SenderName: "Client-A", SenderAddr: "ana@client-a.com"}, d},
	}
	for _, tc := range cases {
		tc.h.Received = recv
		without := cfg(func(s *settings.Settings) { s.Mail.Rules = []settings.MailRule{} })
		if !without.Decide(tc.h, tc.d, nil, mon10).Owed {
			t.Errorf("%s: owed without the rule", tc.rule.Kind)
		}
		with := cfg(func(s *settings.Settings) { s.Mail.Rules = []settings.MailRule{tc.rule} })
		if with.Decide(tc.h, tc.d, nil, mon10).Owed {
			t.Errorf("%s: excluded with the rule", tc.rule.Kind)
		}
	}
}

func TestCompanyDomainDefaultsToAccount(t *testing.T) {
	c := cfg()
	if !slices.Equal(c.Company, []string{"mycompany.test"}) {
		t.Fatalf("company = %v", c.Company)
	}
	c = cfg(func(s *settings.Settings) { s.Mail.CompanyDomains = []string{"Other.test"} })
	if !slices.Equal(c.Company, []string{"other.test"}) {
		t.Fatalf("company = %v", c.Company)
	}
}

func TestNameMatches(t *testing.T) {
	yes := [][2]string{{"no-reply", "noreply"}, {"do_not_reply", "donotreply"}, {"alerts-prod", "alerts"}, {"mailer-daemon", "mailerdaemon"},
		{"notifications2", "notifications"}, {"sentry.noreply", "noreply"}}
	no := [][2]string{{"abbott", "bot"}, {"infoteam", "info"}, {"salesforce-admin2x", "sales"}}
	for _, p := range yes {
		if !nameMatches(p[0], p[1]) {
			t.Errorf("%s should match %s", p[0], p[1])
		}
	}
	for _, p := range no {
		if nameMatches(p[0], p[1]) {
			t.Errorf("%s should not match %s", p[0], p[1])
		}
	}
}

func TestSubjectMatches(t *testing.T) {
	if !subjectMatches("Invoice #123 for October", "invoice #") || !subjectMatches("[Alert] CPU", "alert") {
		t.Fatal("should match")
	}
	if subjectMatches("Alerting setup", "alert") || subjectMatches("Re: weekly report", "weekly report") {
		t.Fatal("should not match")
	}
}

func TestAutomatedHeaders(t *testing.T) {
	yes := []string{"Auto-Submitted: auto-replied\r\n", "Precedence: junk\r\n", "List-Id:\r\n <x.y>\r\n", "X-Auto-Response-Suppress: DR, All\r\n"}
	no := []string{"Auto-Submitted: no\r\n", "Precedence: first-class\r\n", "X-List-Ids: x\r\n", ""}
	for _, h := range yes {
		if !automatedHeaders(h) {
			t.Errorf("%q should be automated", h)
		}
	}
	for _, h := range no {
		if automatedHeaders(h) {
			t.Errorf("%q should not be automated", h)
		}
	}
}

func TestWorkHoursAdd(t *testing.T) {
	w := WorkHoursFrom(settings.Defaults("windows"), loc) // 09:00-17:30, Mon-Fri
	day := func(d, h, m int) time.Time { return time.Date(2026, 11, d, h, m, 0, 0, loc) }
	cases := []struct {
		from time.Time
		d    time.Duration
		want time.Time
	}{
		{day(2, 10, 0), 4 * time.Hour, day(2, 14, 0)},                             // Mon
		{day(2, 16, 0), 4 * time.Hour, day(3, 11, 30)},                            // Mon → Tue
		{time.Date(2026, 10, 30, 20, 0, 0, 0, loc), 4 * time.Hour, day(2, 13, 0)}, // Fri evening → Mon
		{time.Date(2026, 10, 31, 11, 0, 0, 0, loc), time.Hour, day(2, 10, 0)},     // Sat → Mon
		{day(2, 7, 0), time.Hour, day(2, 10, 0)},                                  // before the day starts
	}
	for _, c := range cases {
		if got := w.Add(c.from, c.d); !got.Equal(c.want) {
			t.Errorf("Add(%v, %v) = %v, want %v", c.from, c.d, got, c.want)
		}
	}
	cal := w
	cal.End = cal.Start
	if got := cal.Add(day(2, 20, 0), 4*time.Hour); !got.Equal(day(3, 0, 0)) {
		t.Fatalf("calendar hours: %v", got)
	}
}

func TestWorkHoursBetween(t *testing.T) {
	w := WorkHoursFrom(settings.Defaults("windows"), loc)
	fri17 := time.Date(2026, 10, 30, 17, 0, 0, 0, loc)
	mon10 := time.Date(2026, 11, 2, 10, 0, 0, 0, loc)
	if got := w.Between(fri17, mon10); got != 90*time.Minute {
		t.Fatalf("Between = %v", got)
	}
	if w.Between(mon10, fri17) != 0 {
		t.Fatal("backwards")
	}
}
