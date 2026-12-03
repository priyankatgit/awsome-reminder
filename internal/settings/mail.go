package settings

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Mail rule kinds (see the client email watch design, "Exclude rules").
const (
	MailRuleSender      = "sender"       // a whole sender address
	MailRuleName        = "name"         // part of the sender address's local part
	MailRuleDomain      = "domain"       // the sender's domain
	MailRuleSubject     = "subject"      // words in the subject
	MailRuleHeaders     = "headers"      // automated-mail headers (no value)
	MailRuleDisplayName = "display-name" // display name equals the domain's first label (no value)
)

// DefaultMailCategory is the Outlook category that marks a client email.
const DefaultMailCategory = "aws-reminder"

// MailGraceOptions are the allowed grace periods, in working hours.
var MailGraceOptions = []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour}

// PublicMailDomains are mail providers whose domain says nothing about the
// client: a project is mapped to the whole address there.
var PublicMailDomains = []string{"gmail.com", "outlook.com", "hotmail.com", "yahoo.com", "icloud.com", "proton.me"}

const (
	maxMailRules    = 200
	maxMailProjects = 500
	maxMailDomains  = 20
	maxMailValue    = 200
)

// MailRule is one exclude rule of the "anyone outside my company" source.
type MailRule struct {
	Kind    string `json:"kind"`
	Value   string `json:"value"`   // lowercase; empty for headers and display-name
	BuiltIn bool   `json:"builtIn"` // shipped with the app (Restore defaults brings it back)
}

// Key identifies a rule for the per-rule exclusion counts.
func (r MailRule) Key() string { return r.Kind + ":" + r.Value }

// MailProject maps a client domain (or an address at a public domain) to a tag.
type MailProject struct {
	Key string `json:"key"`
	Tag string `json:"tag"`
}

// Mail is the client email watch configuration. The two switches are per
// device (Outlook is per device); the rest is shared.
type Mail struct {
	CategoryOn bool `json:"categoryOn"`
	OutsideOn  bool `json:"outsideOn"`
	// PromisesOn tracks the promises in the user's own sent email (per device).
	PromisesOn bool `json:"promisesOn"`
	// ChaseOn tracks the questions the user asked clients in sent email, to
	// chase the replies they owe (per device; on by default).
	ChaseOn bool `json:"chaseOn"`
	// ChaseDays is how many working days after the ask to chase (1–10; per
	// device).
	ChaseDays int `json:"chaseDays"`

	Category       string        `json:"category"`
	CompanyDomains []string      `json:"companyDomains"` // empty = the Outlook account's domain
	Grace          time.Duration `json:"grace"`          // nanoseconds
	Rules          []MailRule    `json:"rules"`
	Projects       []MailProject `json:"projects"`
	// PromiseDays is when a promise with no date said is due: this many
	// working days after it was sent (1, 2 or 3).
	PromiseDays int `json:"promiseDays"`
}

// MailShared is the synced part of Mail.
type MailShared struct {
	Category       string
	CompanyDomains []string
	Grace          time.Duration
	Rules          []MailRule
	Projects       []MailProject
	PromiseDays    int // 0 marks a document from a device that predates it
}

var (
	defaultNameParts = []string{"noreply", "donotreply", "notification", "notifications", "alert", "alerts", "mailer",
		"mailerdaemon", "postmaster", "bounce", "bounces", "system", "automated", "report", "reports", "billing",
		"invoice", "invoices", "sales", "orders", "newsletter", "marketing", "info", "support", "admin", "bot"}
	defaultSubjects = []string{"alert", "weekly report", "daily report", "digest", "newsletter", "receipt",
		"invoice #", "order #", "notification", "usage summary"}
)

// DefaultMailRules are the built-in exclude rules.
func DefaultMailRules() []MailRule {
	out := []MailRule{{Kind: MailRuleHeaders, BuiltIn: true}, {Kind: MailRuleDisplayName, BuiltIn: true}}
	for _, v := range defaultNameParts {
		out = append(out, MailRule{Kind: MailRuleName, Value: v, BuiltIn: true})
	}
	for _, v := range defaultSubjects {
		out = append(out, MailRule{Kind: MailRuleSubject, Value: v, BuiltIn: true})
	}
	return out
}

// DefaultMail is the configuration before the user touched it: both sources off.
func DefaultMail() Mail {
	return Mail{Category: DefaultMailCategory, CompanyDomains: []string{}, Grace: 4 * time.Hour,
		Rules: DefaultMailRules(), Projects: []MailProject{}, PromiseDays: 2, ChaseOn: true, ChaseDays: 2}
}

// Shared returns the synced fields.
func (m Mail) Shared() MailShared {
	return MailShared{m.Category, slices.Clone(m.CompanyDomains), m.Grace, slices.Clone(m.Rules), slices.Clone(m.Projects), m.PromiseDays}
}

// WithShared returns m with the synced fields replaced by p.
func (m Mail) WithShared(p MailShared) Mail {
	m.Category, m.Grace = p.Category, p.Grace
	m.CompanyDomains, m.Rules, m.Projects = slices.Clone(p.CompanyDomains), slices.Clone(p.Rules), slices.Clone(p.Projects)
	m.PromiseDays = p.PromiseDays
	return m
}

// Equal reports whether p and q hold the same values (nil and empty lists
// are equal).
func (p MailShared) Equal(q MailShared) bool {
	return p.Category == q.Category && p.Grace == q.Grace && slices.Equal(p.CompanyDomains, q.CompanyDomains) &&
		slices.Equal(p.Rules, q.Rules) && slices.Equal(p.Projects, q.Projects) && p.PromiseDays == q.PromiseDays
}

// normalize trims and lowercases the values the user typed and fills nil
// lists, so equal choices compare equal.
func (m Mail) normalize() Mail {
	m.Category = strings.TrimSpace(m.Category)
	if m.PromiseDays == 0 {
		m.PromiseDays = 2 // a block from before promises
	}
	if m.ChaseDays == 0 {
		m.ChaseDays = 2 // a block from before chasing
	}
	doms := []string{}
	for _, d := range m.CompanyDomains {
		d = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), "@")
		if d != "" && !slices.Contains(doms, d) {
			doms = append(doms, d)
		}
	}
	m.CompanyDomains = doms
	rules := make([]MailRule, 0, len(m.Rules))
	for _, r := range m.Rules {
		r.Kind = strings.TrimSpace(r.Kind)
		r.Value = strings.ToLower(strings.TrimSpace(r.Value))
		if r.Kind == MailRuleSender || r.Kind == MailRuleDomain {
			r.Value = strings.TrimPrefix(r.Value, "@")
		}
		if !slices.Contains(rules, r) {
			rules = append(rules, r)
		}
	}
	m.Rules = rules
	projects := make([]MailProject, 0, len(m.Projects))
	for _, p := range m.Projects {
		p.Key = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(p.Key)), "@")
		p.Tag = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(p.Tag)), "#")
		projects = slices.DeleteFunc(projects, func(o MailProject) bool { return o.Key == p.Key }) // last one wins
		projects = append(projects, p)
	}
	m.Projects = projects
	return m
}

// Normalized is m as Validate expects it (see normalize).
func (m Mail) Normalized() Mail { return m.normalize() }

var (
	mailTagRe    = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
	mailDomainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
)

// Validate checks the mail settings (normalize them first).
func (m Mail) Validate() error {
	if m.Category == "" || len(m.Category) > 64 {
		return errors.New("mail.category: give the category a name (up to 64 characters)")
	}
	if m.PromiseDays < 1 || m.PromiseDays > 3 {
		return fmt.Errorf("mail.promiseDays: %d is not 1, 2 or 3 working days", m.PromiseDays)
	}
	if m.ChaseDays < 1 || m.ChaseDays > 10 {
		return fmt.Errorf("mail.chaseDays: %d is not 1 to 10 working days", m.ChaseDays)
	}
	if !slices.Contains(MailGraceOptions, m.Grace) {
		return fmt.Errorf("mail.grace: %v is not one of 1, 2, 4 or 8 hours", m.Grace)
	}
	if len(m.CompanyDomains) > maxMailDomains {
		return fmt.Errorf("mail.companyDomains: at most %d", maxMailDomains)
	}
	for _, d := range m.CompanyDomains {
		if !mailDomainRe.MatchString(d) {
			return fmt.Errorf("%q is not a domain, e.g. mycompany.com", d)
		}
	}
	if len(m.Rules) > maxMailRules {
		return fmt.Errorf("mail.rules: at most %d", maxMailRules)
	}
	for _, r := range m.Rules {
		switch r.Kind {
		case MailRuleHeaders, MailRuleDisplayName:
			if r.Value != "" {
				return fmt.Errorf("mail.rules: %s takes no value", r.Kind)
			}
		case MailRuleSender:
			if !strings.Contains(r.Value, "@") || len(r.Value) > maxMailValue {
				return fmt.Errorf("%q is not an email address", r.Value)
			}
		case MailRuleDomain:
			if !mailDomainRe.MatchString(r.Value) {
				return fmt.Errorf("%q is not a domain, e.g. example.com", r.Value)
			}
		case MailRuleName, MailRuleSubject:
			if r.Value == "" || len(r.Value) > maxMailValue {
				return errors.New("Type what the rule should match")
			}
		default:
			return fmt.Errorf("mail.rules: unknown kind %q", r.Kind)
		}
	}
	if len(m.Projects) > maxMailProjects {
		return fmt.Errorf("mail.projects: at most %d", maxMailProjects)
	}
	for _, p := range m.Projects {
		if p.Key == "" {
			return errors.New("mail.projects: empty domain")
		}
		if !mailTagRe.MatchString(p.Tag) {
			return fmt.Errorf("%q: tags start with a letter and use a-z, 0-9, - or _", p.Tag)
		}
	}
	return nil
}

// MailKeyFor is the Projects key of a sender: the domain, or the whole
// address at a public mail domain.
func MailKeyFor(addr string) string {
	addr = strings.ToLower(strings.TrimSpace(addr))
	_, dom, ok := strings.Cut(addr, "@")
	if !ok {
		return addr
	}
	if slices.Contains(PublicMailDomains, dom) {
		return addr
	}
	return dom
}

// ProjectFor returns the tag mapped to the sender's key, if any.
func (m Mail) ProjectFor(addr string) (string, bool) {
	k := MailKeyFor(addr)
	for _, p := range m.Projects {
		if p.Key == k {
			return p.Tag, true
		}
	}
	return "", false
}

// mailWire is Mail's JSON shape with optional fields, so settings saved
// before a field existed get its default.
type mailWire struct {
	CategoryOn     bool          `json:"categoryOn"`
	OutsideOn      bool          `json:"outsideOn"`
	PromisesOn     bool          `json:"promisesOn"`
	Category       *string       `json:"category"`
	CompanyDomains []string      `json:"companyDomains"`
	Grace          *int64        `json:"grace"`
	Rules          []MailRule    `json:"rules"` // nil = the defaults; [] = none
	Projects       []MailProject `json:"projects"`
	PromiseDays    *int          `json:"promiseDays"`
	ChaseOn        *bool         `json:"chaseOn"` // nil = on
	ChaseDays      int           `json:"chaseDays"`
}

func (m Mail) toWire() *mailWire {
	g := int64(m.Grace)
	w := &mailWire{m.CategoryOn, m.OutsideOn, m.PromisesOn, &m.Category, slices.Clone(m.CompanyDomains), &g,
		slices.Clone(m.Rules), slices.Clone(m.Projects), &m.PromiseDays, &m.ChaseOn, m.ChaseDays}
	if w.CompanyDomains == nil {
		w.CompanyDomains = []string{}
	}
	if w.Rules == nil {
		w.Rules = []MailRule{}
	}
	if w.Projects == nil {
		w.Projects = []MailProject{}
	}
	return w
}

func (w *mailWire) toMail() Mail {
	m := DefaultMail()
	if w == nil {
		return m
	}
	m.CategoryOn, m.OutsideOn, m.PromisesOn = w.CategoryOn, w.OutsideOn, w.PromisesOn
	if w.PromiseDays != nil {
		m.PromiseDays = *w.PromiseDays
	}
	if w.ChaseOn != nil {
		m.ChaseOn = *w.ChaseOn
	}
	if w.ChaseDays != 0 {
		m.ChaseDays = w.ChaseDays
	}
	if w.Category != nil {
		m.Category = *w.Category
	}
	if w.CompanyDomains != nil {
		m.CompanyDomains = w.CompanyDomains
	}
	if w.Grace != nil {
		m.Grace = time.Duration(*w.Grace)
	}
	if w.Rules != nil {
		m.Rules = w.Rules
	}
	if w.Projects != nil {
		m.Projects = w.Projects
	}
	return m
}
