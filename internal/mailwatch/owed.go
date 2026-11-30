package mailwatch

import (
	"slices"
	"strings"
	"time"

	"awesome-reminder/internal/settings"
)

// Config is what the owed decision needs, built once per poll.
type Config struct {
	CategoryOn, OutsideOn bool
	Category              string
	Company               []string // lowercase company domains
	Me                    []string // the user's own lowercase addresses
	Rules                 []settings.MailRule
	Grace                 time.Duration
	Hours                 WorkHours
}

// NewConfig builds the decision config from the settings and the user's own
// addresses. Company domains left empty in Settings mean the domains of
// those addresses.
func NewConfig(s settings.Settings, me []string, loc *time.Location) Config {
	m := s.Mail.Normalized()
	c := Config{CategoryOn: m.CategoryOn, OutsideOn: m.OutsideOn, Category: m.Category,
		Company: slices.Clone(m.CompanyDomains), Rules: m.Rules, Grace: m.Grace, Hours: WorkHoursFrom(s, loc)}
	for _, a := range me {
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" && !slices.Contains(c.Me, a) {
			c.Me = append(c.Me, a)
		}
	}
	if len(c.Company) == 0 {
		c.Company = AccountDomains(c.Me)
	}
	return c
}

// AccountDomains are the distinct domains of the given addresses.
func AccountDomains(me []string) []string {
	var out []string
	for _, a := range me {
		if d := domainOf(a); d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

func (c Config) company(addr string) bool {
	dom := domainOf(addr)
	for _, d := range c.Company {
		if domainMatches(dom, d) {
			return true
		}
	}
	return false
}

func (c Config) isMe(addr string) bool { return slices.Contains(c.Me, strings.ToLower(addr)) }

// excludedBy returns the first rule that excludes the email from the
// outside-company source, or nil.
func (c Config) excludedBy(sender, name, subject, headers string) *settings.MailRule {
	for i := range c.Rules {
		if matchRule(c.Rules[i], sender, name, subject, headers) {
			r := c.Rules[i]
			return &r
		}
	}
	return nil
}

// Prefilter makes the cheap decision on a table row: whether either source
// may accept the email, so it is worth opening. An empty sender address
// (an Exchange sender) stays a candidate of the outside source until the
// details resolve it. excludedBy is the rule that rejected the outside
// source, if one did.
func (c Config) Prefilter(h Header) (byCategory, outside bool, excludedBy *settings.MailRule) {
	if h.FlagComplete {
		return false, false, nil
	}
	byCategory = c.CategoryOn && hasCategory(h.Categories, c.Category)
	if !c.OutsideOn {
		return byCategory, false, nil
	}
	sender := strings.ToLower(strings.TrimSpace(h.SenderAddr))
	if sender == "" {
		return byCategory, true, nil
	}
	if c.company(sender) || c.isMe(sender) {
		return byCategory, false, nil
	}
	if r := c.excludedBy(sender, h.SenderName, h.Subject, ""); r != nil {
		return byCategory, false, r
	}
	return byCategory, true, nil
}

// Verdict is the full decision on one email.
type Verdict struct {
	Owed           bool
	ByCategoryOnly bool               // only the category made it a client email
	Client         bool               // a source accepts it (owed or not yet)
	ExcludedBy     *settings.MailRule // the rule that rejected the outside source
	At             time.Time          // when it is (or becomes) owed: received + grace in working hours
}

// Decide is the full owed decision: a client email (category, or outside the
// company with no exclude rule), addressed to the user in To, with no reply
// of theirs in the conversation since, and past the grace period at now.
// An email the user tagged with the category is a deliberate "remind me":
// it is owed at once, with no grace period, even when they are only in Cc.
// sentAfter reports a reply in the conversation sent after the given time.
func (c Config) Decide(h Header, d Details, sentAfter func(conv string, after time.Time) bool, now time.Time) Verdict {
	sender := strings.ToLower(strings.TrimSpace(d.SenderAddr))
	if sender == "" {
		sender = strings.ToLower(strings.TrimSpace(h.SenderAddr))
	}
	var v Verdict
	if h.FlagComplete {
		return v // dealt with in Outlook already
	}
	byCat := c.CategoryOn && hasCategory(h.Categories, c.Category)
	outside := false
	if c.OutsideOn && sender != "" && !c.company(sender) && !c.isMe(sender) {
		v.ExcludedBy = c.excludedBy(sender, h.SenderName, h.Subject, d.Headers)
		outside = v.ExcludedBy == nil
	}
	if !byCat && !outside {
		return v
	}
	v.Client, v.ByCategoryOnly = true, byCat && !outside
	direct := false
	for _, to := range d.To {
		if c.isMe(strings.TrimSpace(to)) {
			direct = true
			break
		}
	}
	if !direct && !byCat {
		v.Client = false
		return v
	}
	if h.Replied || (sentAfter != nil && sentAfter(h.ConversationID, h.Received)) {
		v.Client = false
		return v
	}
	if byCat {
		v.At = h.Received // tagged on purpose: no grace period
	} else {
		v.At = c.Hours.Add(h.Received, c.Grace)
	}
	v.Owed = !v.At.After(now)
	return v
}
