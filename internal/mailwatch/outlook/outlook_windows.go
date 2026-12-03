//go:build windows

// Package outlook reads classic Outlook through COM (go-ole, no cgo). It
// attaches to a running Outlook with GetActiveObject only, so Outlook is
// never started; it opens no window except Display on the user's click.
// All COM work runs on one OS thread in a single-threaded apartment, and
// every object a job obtains is released when the job ends.
package outlook

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"

	"awesome-reminder/internal/mailwatch"
)

type job struct {
	fn   func() error
	done chan error
}

// Reader owns the one COM thread. The mail watch uses it through
// mailwatch.Reader (Poll, Display); other features (calendar, sent mail)
// run their own jobs on the same thread with Do.
type Reader struct {
	jobs chan job
}

var _ mailwatch.Reader = (*Reader)(nil)

// New starts the COM thread and returns the reader. Create one per app.
func New() *Reader {
	r := &Reader{jobs: make(chan job)}
	ready := make(chan struct{})
	go r.loop(ready)
	<-ready
	return r
}

func (r *Reader) loop(ready chan<- struct{}) {
	runtime.LockOSThread() // COM apartments belong to a thread; this one never unlocks
	initErr := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED)
	if c := hresult(initErr); initErr != nil && c != hrSFalse && c != hrChangedMode {
		// Without COM every job fails with this error.
	} else {
		initErr = nil
	}
	close(ready)
	for j := range r.jobs {
		if initErr != nil {
			j.done <- classify("CoInitializeEx", initErr)
			continue
		}
		j.done <- j.fn()
	}
}

// run hands fn to the COM thread and waits for it, or for ctx. A job that
// outlives ctx still finishes on the COM thread (a COM call can't be
// interrupted); the watcher's callback checks ctx between emails.
func (r *Reader) run(ctx context.Context, fn func() error) error {
	done := make(chan error, 1)
	select {
	case r.jobs <- job{fn, done}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Session is one attached Outlook, valid only inside the job it was given
// to. Every object obtained through it is released when the job ends.
type Session struct {
	s   scope
	ns  *ole.IDispatch
	ctx context.Context
}

// attach finds the running Outlook. It never starts one.
func attach(ctx context.Context) (*Session, error) {
	unk, err := oleutil.GetActiveObject("Outlook.Application")
	if err != nil {
		switch hresult(err) {
		case hrUnavailable, hrClassString:
			return nil, mailwatch.ErrNotRunning
		}
		return nil, classify("GetActiveObject", err)
	}
	app, err := unk.QueryInterface(ole.IID_IDispatch)
	unk.Release()
	if err != nil {
		return nil, classify("QueryInterface", err)
	}
	ss := &Session{ctx: ctx}
	ss.s.keep(app)
	if ss.ns, err = ss.s.obj(app, true, "GetNamespace", "MAPI"); err != nil {
		ss.s.release()
		return nil, classify("GetNamespace", err)
	}
	return ss, nil
}

// Do attaches to the running Outlook (never starting it) and runs fn on the
// COM thread; mailwatch.ErrNotRunning when Outlook is not running.
func (r *Reader) Do(ctx context.Context, fn func(*Session) error) error {
	return r.run(ctx, func() error {
		ss, err := attach(ctx)
		if err != nil {
			return err
		}
		defer ss.s.release()
		return fn(ss)
	})
}

// Poll implements mailwatch.Reader.
func (r *Reader) Poll(ctx context.Context, fn func(mailwatch.Conn) error) error {
	return r.Do(ctx, func(ss *Session) error { return fn(ss) })
}

// Default folder IDs (OlDefaultFolders) for Session.Folder.
const (
	FolderDeletedItems = olFolderDeleted
	FolderSentMail     = olFolderSent
	FolderInbox        = olFolderInbox
	FolderCalendar     = 9
)

// Folder returns a default folder of the default store by its
// OlDefaultFolders ID (FolderInbox, FolderSentMail, FolderCalendar…).
func (ss *Session) Folder(id int) (*ole.IDispatch, error) {
	f, err := ss.s.obj(ss.ns, true, "GetDefaultFolder", int32(id))
	if err != nil {
		return nil, classify("GetDefaultFolder", err)
	}
	return f, nil
}

// Body returns an email's plain-text body cut to limit characters with the
// quoted thread removed (see PlainBody).
func (ss *Session) Body(entryID string, limit int) (string, error) {
	var s scope
	defer s.release()
	mail, err := s.obj(ss.ns, true, "GetItemFromID", entryID)
	if err != nil {
		return "", classify("GetItemFromID", err)
	}
	body, err := str(mail, "Body")
	if err != nil {
		return "", classify("Body", err)
	}
	return PlainBody(body, limit), nil
}

var (
	user32                    = syscall.NewLazyDLL("user32.dll")
	procAllowSetForegroundWin = user32.NewProc("AllowSetForegroundWindow")
)

const asfwAny = ^uintptr(0) // ASFW_ANY

func (r *Reader) Display(ctx context.Context, entryID string) error {
	return r.run(ctx, func() error {
		ss, err := attach(ctx)
		if err != nil {
			return err
		}
		defer ss.s.release()
		mail, err := ss.s.obj(ss.ns, true, "GetItemFromID", entryID)
		if err != nil {
			if errors.Is(classify("", err), mailwatch.ErrBlocked) {
				return mailwatch.ErrBlocked
			}
			return errors.New("This email is no longer in Outlook")
		}
		// The click came from our window, so we may hand the foreground on.
		procAllowSetForegroundWin.Call(asfwAny)
		if err := call(mail, "Display", false); err != nil {
			return classify("Display", err)
		}
		if insp, err := ss.s.obj(mail, false, "GetInspector"); err == nil {
			_ = call(insp, "Activate")
		}
		return nil
	})
}

// Me lists the SMTP addresses of the profile's accounts.
func (ss *Session) Me() ([]string, error) {
	var out []string
	add := func(a string) {
		if a = strings.ToLower(strings.TrimSpace(a)); strings.Contains(a, "@") && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	accounts, err := ss.s.obj(ss.ns, false, "Accounts")
	if err != nil {
		return nil, classify("Accounts", err)
	}
	n, err := num(accounts, "Count")
	if err != nil {
		return nil, classify("Accounts.Count", err)
	}
	for i := int32(1); i <= int32(n); i++ {
		acc, err := ss.s.obj(accounts, false, "Item", i)
		if err != nil {
			continue
		}
		if a, err := str(acc, "SmtpAddress"); err == nil {
			add(a)
		}
	}
	// Not Namespace.CurrentUser: it is guarded by Outlook's programmatic
	// access security and its Exchange lookup stalled for over 20 s in the
	// dry run. The accounts' SmtpAddress is enough.
	return out, nil
}

// propString reads a string MAPI property through an object's
// PropertyAccessor: local data, no address book lookup (GetExchangeUser
// stalled Outlook for seconds per recipient in the dry run).
func propString(s *scope, d *ole.IDispatch, prop string) string {
	return asString(propValue(s, d, prop))
}

// propValue reads any MAPI property through the PropertyAccessor; nil when
// it is missing.
func propValue(s *scope, d *ole.IDispatch, prop string) any {
	pa, err := s.obj(d, false, "PropertyAccessor")
	if err != nil {
		return nil
	}
	v, err := value(pa, true, "GetProperty", prop)
	if err != nil {
		return nil
	}
	return v
}

// table opens a folder's Table restricted to the last 7 days (a
// locale-independent DASL macro), with the given columns. If the filter is
// refused it falls back to the whole folder sorted newest first; sorted
// reports that, so the caller stops at the first row older than since.
func (ss *Session) table(folderID int, dateProp, sortProp string, cols []string) (tbl *ole.IDispatch, sorted bool, err error) {
	folder, err := ss.Folder(folderID)
	if err != nil {
		return nil, false, err
	}
	filter := `@SQL=%last7days("` + dateProp + `")%`
	if dateProp != "" {
		tbl, err = ss.s.obj(folder, true, "GetTable", filter, int32(olUserItems))
	}
	if dateProp == "" || err != nil {
		if errors.Is(classify("", err), mailwatch.ErrBlocked) {
			return nil, false, mailwatch.ErrBlocked
		}
		if tbl, err = ss.s.obj(folder, true, "GetTable", "", int32(olUserItems)); err != nil {
			return nil, false, classify("GetTable", err)
		}
		if err := call(tbl, "Sort", sortProp, true); err != nil {
			return nil, false, classify("Table.Sort", err)
		}
		sorted = true
	}
	columns, err := ss.s.obj(tbl, false, "Columns")
	if err != nil {
		return nil, false, classify("Table.Columns", err)
	}
	if err := call(columns, "RemoveAll"); err != nil {
		return nil, false, classify("Columns.RemoveAll", err)
	}
	for _, c := range cols {
		if err := call(columns, "Add", c); err != nil { // the returned Column is released at once
			return nil, false, classify("Columns.Add", err)
		}
	}
	return tbl, sorted, nil
}

// rows walks a table, calling fn with each row's values and the row (for
// BinaryToString) until fn returns false. Row objects are released as it
// goes, not at the end of the job.
func (ss *Session) rows(tbl *ole.IDispatch, fn func(vals []any, row *ole.IDispatch) bool) error {
	for {
		if err := ss.ctx.Err(); err != nil {
			return err
		}
		end, err := value(tbl, false, "EndOfTable")
		if err != nil {
			return classify("Table.EndOfTable", err)
		}
		if b, _ := end.(bool); b {
			return nil
		}
		var rs scope
		row, err := rs.obj(tbl, true, "GetNextRow")
		if err != nil {
			return classify("Table.GetNextRow", err)
		}
		v, err := value(row, true, "GetValues")
		if err != nil {
			rs.release()
			return classify("Row.GetValues", err)
		}
		vals, _ := v.([]any)
		more := fn(vals, row)
		rs.release()
		if !more {
			return nil
		}
	}
}

func at(vals []any, i int) any {
	if i < len(vals) {
		return vals[i]
	}
	return nil
}

func binaryString(row *ole.IDispatch, col int) string {
	v, err := value(row, true, "BinaryToString", int32(col))
	if err != nil {
		return ""
	}
	return asString(v)
}

// maxRecipients bounds the recipients read per email (a mail to a big list
// is not a personal one anyway).
const maxRecipients = 100

var inboxCols = []string{"EntryID", "MessageClass", "Subject", "ReceivedTime", "SenderName", "SenderEmailAddress",
	"Categories", propMessageID, propFlagStatus, propSenderSMTP, propLastVerb, propConversation}

// Inbox reads the Inbox's mail received since, from its Table.
func (ss *Session) Inbox(since time.Time) ([]mailwatch.Header, error) {
	tbl, sorted, err := ss.table(olFolderInbox, "urn:schemas:httpmail:datereceived", "[ReceivedTime]", inboxCols)
	if err != nil {
		return nil, err
	}
	var out []mailwatch.Header
	err = ss.rows(tbl, func(v []any, row *ole.IDispatch) bool {
		recv := asLocalTime(at(v, 3))
		if recv.Before(since) {
			return !sorted // sorted newest first: nothing newer follows
		}
		if class := asString(at(v, 1)); !strings.HasPrefix(strings.ToUpper(class), "IPM.NOTE") {
			return true // meeting requests, reports and the like
		}
		sender := asString(at(v, 9))
		if sender == "" {
			if a := asString(at(v, 5)); strings.Contains(a, "@") {
				sender = a
			}
		}
		out = append(out, mailwatch.Header{
			EntryID: asString(at(v, 0)), Subject: asString(at(v, 2)), Received: recv,
			SenderName: asString(at(v, 4)), SenderAddr: strings.ToLower(sender),
			Categories: mailwatch.SplitCategories(asString(at(v, 6))), MessageID: asString(at(v, 7)),
			FlagComplete:   asInt(at(v, 8)) == olFlagComplete,
			Replied:        verbReplied(asInt(at(v, 10))),
			ConversationID: binaryString(row, 12),
		})
		return true
	})
	return out, err
}

// Sent maps each conversation in Sent Items since to its latest SentOn.
func (ss *Session) Sent(since time.Time) (map[string]time.Time, error) {
	tbl, sorted, err := ss.table(olFolderSent, "urn:schemas:httpmail:date", "[SentOn]", []string{"SentOn", propConversation})
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	err = ss.rows(tbl, func(v []any, row *ole.IDispatch) bool {
		on := asLocalTime(at(v, 0))
		if on.Before(since) {
			return !sorted
		}
		if conv := binaryString(row, 2); conv != "" && on.After(out[conv]) {
			out[conv] = on
		}
		return true
	})
	return out, err
}

// sentCols are the Sent Items table columns SentMail reads. The
// conversation stays the 6th column (binaryString counts from 1).
var sentCols = []string{"EntryID", "MessageClass", "Subject", "SentOn", propMessageID, propConversation, propFlagStatus}

// olFlagMarked is a follow-up flag still set (FlagStatus 2).
const olFlagMarked = 2

// SentMail reads Sent Items' mail sent since (14 days for promises, longer
// than the 7-day filter macro): the whole folder's table sorted newest
// first, stopping at the first older row.
func (ss *Session) SentMail(since time.Time) ([]mailwatch.SentMail, error) {
	tbl, _, err := ss.table(olFolderSent, "", "[SentOn]", sentCols)
	if err != nil {
		return nil, err
	}
	var out []mailwatch.SentMail
	err = ss.rows(tbl, func(v []any, row *ole.IDispatch) bool {
		on := asLocalTime(at(v, 3))
		if on.Before(since) {
			return false
		}
		if class := asString(at(v, 1)); !strings.HasPrefix(strings.ToUpper(class), "IPM.NOTE") {
			return true
		}
		out = append(out, mailwatch.SentMail{EntryID: asString(at(v, 0)), Subject: asString(at(v, 2)), SentOn: on,
			MessageID: asString(at(v, 4)), ConversationID: binaryString(row, 6), Flagged: asInt(at(v, 6)) == olFlagMarked})
		return true
	})
	return out, err
}

// maxSentBody bounds the body read from one sent email, in characters.
const maxSentBody = 20000

// SentDetails opens one sent email for its recipients (names and SMTP
// addresses from local properties) and its plain-text body.
func (ss *Session) SentDetails(entryID string) (mailwatch.SentDetails, error) {
	var s scope
	defer s.release()
	mail, err := s.obj(ss.ns, true, "GetItemFromID", entryID)
	if err != nil {
		return mailwatch.SentDetails{}, classify("GetItemFromID", err)
	}
	var d mailwatch.SentDetails
	recips, err := s.obj(mail, false, "Recipients")
	if err != nil {
		return d, classify("Recipients", err)
	}
	n, err := num(recips, "Count")
	if err != nil {
		return d, classify("Recipients.Count", err)
	}
	for i := int32(1); i <= int32(n) && i <= maxRecipients; i++ {
		rc, err := s.obj(recips, false, "Item", i)
		if err != nil {
			continue
		}
		typ, _ := num(rc, "Type")
		name, _ := str(rc, "Name")
		addr := propString(&s, rc, propSMTPAddress)
		if !strings.Contains(addr, "@") {
			addr, _ = str(rc, "Address")
		}
		addr = strings.ToLower(strings.TrimSpace(addr))
		if !strings.Contains(addr, "@") {
			continue
		}
		d.Recipients = append(d.Recipients, mailwatch.Recipient{Name: name, Addr: addr, To: typ == olTo})
	}
	body, err := str(mail, "Body")
	if err != nil {
		if c := classify("Body", err); errors.Is(c, mailwatch.ErrBlocked) {
			return d, c
		}
		return d, nil
	}
	if r := []rune(body); len(r) > maxSentBody {
		body = string(r[:maxSentBody])
	}
	d.Body = body
	return d, nil
}

// Details opens one email for its recipients, headers and preview.
func (ss *Session) Details(entryID string) (mailwatch.Details, error) {
	var s scope // released per email, not at the end of the poll
	defer s.release()
	mail, err := s.obj(ss.ns, true, "GetItemFromID", entryID)
	if err != nil {
		return mailwatch.Details{}, classify("GetItemFromID", err)
	}
	var d mailwatch.Details
	if a := propString(&s, mail, propSenderSMTP); strings.Contains(a, "@") {
		d.SenderAddr = strings.ToLower(a)
	} else if a, err := str(mail, "SenderEmailAddress"); err == nil && strings.Contains(a, "@") {
		d.SenderAddr = strings.ToLower(a)
	} else if err != nil {
		return d, classify("SenderEmailAddress", err)
	}
	recips, err := s.obj(mail, false, "Recipients")
	if err != nil {
		return d, classify("Recipients", err)
	}
	n, err := num(recips, "Count")
	if err != nil {
		return d, classify("Recipients.Count", err)
	}
	for i := int32(1); i <= int32(n) && i <= maxRecipients; i++ {
		rc, err := s.obj(recips, false, "Item", i)
		if err != nil {
			continue
		}
		typ, _ := num(rc, "Type")
		addr := propString(&s, rc, propSMTPAddress)
		if !strings.Contains(addr, "@") {
			addr, _ = str(rc, "Address")
		}
		addr = strings.ToLower(strings.TrimSpace(addr))
		if !strings.Contains(addr, "@") {
			continue
		}
		if typ == olTo {
			d.To = append(d.To, addr)
		} else {
			d.CC = append(d.CC, addr)
		}
	}
	if pa, err := s.obj(mail, false, "PropertyAccessor"); err == nil {
		if v, err := value(pa, true, "GetProperty", propHeaders); err == nil {
			d.Headers = asString(v)
		}
	}
	if body, err := str(mail, "Body"); err == nil {
		d.Preview = PlainBody(body, mailwatch.PreviewLimit)
	} else if errors.Is(classify("", err), mailwatch.ErrBlocked) {
		return d, mailwatch.ErrBlocked
	}
	return d, nil
}

// State reports where an email is now: its folder, flag and categories.
func (ss *Session) State(entryID string) (mailwatch.State, error) {
	var s scope
	defer s.release()
	mail, err := s.obj(ss.ns, true, "GetItemFromID", entryID)
	if err != nil {
		switch hresult(err) {
		case hrNotFound, hrInvalidEntryID, hrInvalidArg:
			return mailwatch.State{Found: false}, nil // deleted for good, or moved out of reach
		}
		return mailwatch.State{}, classify("GetItemFromID", err) // offline, busy, blocked: not an answer
	}
	st := mailwatch.State{Found: true, Folder: mailwatch.FolderOther}
	flag, _ := num(mail, "FlagStatus")
	st.FlagComplete = flag == olFlagComplete
	cats, _ := str(mail, "Categories")
	st.Categories = mailwatch.SplitCategories(cats)
	st.Replied = verbReplied(asInt(propValue(&s, mail, propLastVerb)))
	parent, err := s.obj(mail, false, "Parent")
	if err != nil {
		return st, nil
	}
	pid, _ := str(parent, "EntryID")
	name, _ := str(parent, "Name")
	for _, f := range []struct {
		id   int
		into mailwatch.Folder
	}{{olFolderInbox, mailwatch.FolderInbox}, {olFolderDeleted, mailwatch.FolderDeleted}} {
		if folder, err := s.obj(ss.ns, true, "GetDefaultFolder", int32(f.id)); err == nil {
			if id, _ := str(folder, "EntryID"); id != "" && id == pid {
				st.Folder = f.into
				return st, nil
			}
		}
	}
	if strings.EqualFold(strings.TrimSpace(name), "Archive") {
		st.Folder = mailwatch.FolderArchive
	}
	return st, nil
}
