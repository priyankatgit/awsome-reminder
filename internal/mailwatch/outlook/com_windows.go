//go:build windows

package outlook

import (
	"errors"
	"fmt"
	"strings"
	"time"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"

	"awesome-reminder/internal/mailwatch"
)

// HRESULTs this package tells apart.
const (
	hrAccessDenied   = 0x80070005 // E_ACCESSDENIED: Object Model Guard refused
	hrAbort          = 0x80004004 // E_ABORT: the user denied the security prompt
	hrUnavailable    = 0x800401E3 // MK_E_UNAVAILABLE: not in the running object table
	hrClassString    = 0x800401F3 // CO_E_CLASSSTRING: Outlook is not installed
	hrCallRejected   = 0x80010001 // RPC_E_CALL_REJECTED: Outlook is busy (a dialog is open)
	hrRetryLater     = 0x8001010A // RPC_E_SERVERCALL_RETRYLATER
	hrDispException  = 0x80020009 // DISP_E_EXCEPTION: the real code is in EXCEPINFO
	hrNotFound       = 0x8004010F // MAPI_E_NOT_FOUND: the item is gone
	hrInvalidEntryID = 0x80040107 // MAPI_E_INVALID_ENTRYID
	hrInvalidArg     = 0x80070057 // E_INVALIDARG: a malformed EntryID
	hrSFalse         = 0x00000001 // S_FALSE: COM was already initialised on this thread
	hrChangedMode    = 0x80010106 // RPC_E_CHANGED_MODE
	olFolderInbox    = 6
	olFolderSent     = 5
	olFolderDeleted  = 3
	olFlagComplete   = 1
	olTo             = 1
	olUserItems      = 0
	propMessageID    = "http://schemas.microsoft.com/mapi/proptag/0x1035001F"
	propFlagStatus   = "http://schemas.microsoft.com/mapi/proptag/0x10900003"
	propSenderSMTP   = "http://schemas.microsoft.com/mapi/proptag/0x5D01001F"
	propConversation = "http://schemas.microsoft.com/mapi/proptag/0x30130102"
	propHeaders      = "http://schemas.microsoft.com/mapi/proptag/0x007D001F"
	propSMTPAddress  = "http://schemas.microsoft.com/mapi/proptag/0x39FE001F"
	propLastVerb     = "http://schemas.microsoft.com/mapi/proptag/0x10810003" // PR_LAST_VERB_EXECUTED
	verbReply        = 102
	verbReplyAll     = 103
)

// verbReplied reports a last verb of Reply or Reply All.
func verbReplied(v int64) bool { return v == verbReply || v == verbReplyAll }

// errBusy: Outlook rejected the call because it is busy; the next poll
// tries again.
var errBusy = errors.New("Outlook was busy; trying again in 5 minutes")

// hresult digs the HRESULT out of a go-ole error (the EXCEPINFO code for a
// DISP_E_EXCEPTION).
func hresult(err error) uint32 {
	var oe *ole.OleError
	if !errors.As(err, &oe) {
		return 0
	}
	code := uint32(oe.Code())
	if code == hrDispException {
		if ei, ok := oe.SubError().(ole.EXCEPINFO); ok && ei.SCODE() != 0 {
			return ei.SCODE()
		}
	}
	return code
}

// classify turns a COM failure into an error that carries only the step and
// the HRESULT: Outlook's own descriptions can quote item text, which must
// never reach a log line.
func classify(step string, err error) error {
	code := hresult(err)
	switch code {
	case hrAccessDenied, hrAbort:
		return fmt.Errorf("%w (%s: 0x%08X)", mailwatch.ErrBlocked, step, code)
	case hrCallRejected, hrRetryLater:
		return errBusy
	}
	if code == 0 {
		return fmt.Errorf("%s failed", step)
	}
	return fmt.Errorf("%s failed (0x%08X)", step, code)
}

// scope tracks the COM objects one job obtained, released in reverse order
// at its end, so Outlook can close normally between polls.
type scope struct{ objs []*ole.IDispatch }

func (s *scope) keep(d *ole.IDispatch) *ole.IDispatch {
	if d != nil {
		s.objs = append(s.objs, d)
	}
	return d
}

func (s *scope) release() {
	for i := len(s.objs) - 1; i >= 0; i-- {
		s.objs[i].Release()
	}
	s.objs = nil
}

// value calls a property getter (or method, when call is true) and returns
// its Go value, clearing the VARIANT.
func value(d *ole.IDispatch, call bool, name string, args ...any) (any, error) {
	var (
		v   *ole.VARIANT
		err error
	)
	if call {
		v, err = oleutil.CallMethod(d, name, args...)
	} else {
		v, err = oleutil.GetProperty(d, name, args...)
	}
	if err != nil {
		return nil, err
	}
	defer v.Clear()
	if v.VT == ole.VT_DISPATCH || v.VT == ole.VT_UNKNOWN {
		return nil, fmt.Errorf("%s: an object, not a value", name)
	}
	if v.VT&ole.VT_ARRAY != 0 {
		return v.ToArray().ToValueArray(), nil
	}
	return v.Value(), nil
}

// call runs a method for its effect, releasing whatever it returns (a
// Columns.Add Column, for one).
func call(d *ole.IDispatch, name string, args ...any) error {
	v, err := oleutil.CallMethod(d, name, args...)
	if err != nil {
		return err
	}
	return v.Clear() // VariantClear releases a returned object too
}

// obj calls a getter (or method) returning an object, kept in s.
func (s *scope) obj(d *ole.IDispatch, call bool, name string, args ...any) (*ole.IDispatch, error) {
	var (
		v   *ole.VARIANT
		err error
	)
	if call {
		v, err = oleutil.CallMethod(d, name, args...)
	} else {
		v, err = oleutil.GetProperty(d, name, args...)
	}
	if err != nil {
		return nil, err
	}
	if v.VT != ole.VT_DISPATCH || v.ToIDispatch() == nil {
		v.Clear()
		return nil, fmt.Errorf("%s: no object", name)
	}
	return s.keep(v.ToIDispatch()), nil
}

func str(d *ole.IDispatch, name string, args ...any) (string, error) {
	v, err := value(d, false, name, args...)
	if err != nil {
		return "", err
	}
	return asString(v), nil
}

func num(d *ole.IDispatch, name string) (int64, error) {
	v, err := value(d, false, name)
	if err != nil {
		return 0, err
	}
	return asInt(v), nil
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any: // a multi-valued string property
		parts := make([]string, 0, len(x))
		for _, p := range x {
			if s, ok := p.(string); ok && s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

func asInt(v any) int64 {
	switch x := v.(type) {
	case int8:
		return int64(x)
	case uint8:
		return int64(x)
	case int16:
		return int64(x)
	case uint16:
		return int64(x)
	case int32:
		return int64(x)
	case uint32:
		return int64(x)
	case int64:
		return x
	case uint64:
		return int64(x)
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

// asLocalTime reads an Outlook date given in local time. go-ole builds the
// time.Time with the wall clock in UTC; the wall clock is local.
func asLocalTime(v any) time.Time {
	t, ok := v.(time.Time)
	if !ok || t.IsZero() {
		return time.Time{}
	}
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.Local)
}
