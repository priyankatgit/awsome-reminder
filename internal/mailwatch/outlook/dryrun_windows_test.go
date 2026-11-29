//go:build windows

package outlook

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"awesome-reminder/internal/mailwatch"
)

// TestDryRun is a read-only pass against the real Outlook on this computer.
// It runs only with AR_OUTLOOK_DRYRUN=1, never starts Outlook, changes
// nothing, and logs counts and timings only: no subjects, names or
// addresses.
//
//	AR_OUTLOOK_DRYRUN=1 go test ./internal/mailwatch/outlook -run TestDryRun -v
func TestDryRun(t *testing.T) {
	if os.Getenv("AR_OUTLOOK_DRYRUN") != "1" {
		t.Skip("set AR_OUTLOOK_DRYRUN=1 to read the real Outlook (read-only)")
	}
	r := New()
	ctx, cancel := context.WithTimeout(context.Background(), mailwatch.PollTimeout)
	defer cancel()
	ms := func(start time.Time) int64 { return time.Since(start).Milliseconds() }
	total := time.Now()
	err := r.Poll(ctx, func(c mailwatch.Conn) error {
		t.Logf("attach: %dms", ms(total))
		start := time.Now()
		me, err := c.Me()
		if err != nil {
			return err
		}
		t.Logf("me: %d address(es), %dms", len(me), ms(start))

		since := time.Now().Add(-mailwatch.Window)
		start = time.Now()
		rows, err := c.Inbox(since)
		if err != nil {
			return err
		}
		withID, withConv, withSMTP, withCat, flagged, repliedVerb := 0, 0, 0, 0, 0, 0
		var newest time.Duration = -1
		for _, h := range rows {
			if h.MessageID != "" {
				withID++
			}
			if h.ConversationID != "" {
				withConv++
			}
			if h.SenderAddr != "" {
				withSMTP++
			}
			if len(h.Categories) > 0 {
				withCat++
			}
			if h.FlagComplete {
				flagged++
			}
			if h.Replied {
				repliedVerb++
			}
			if age := time.Since(h.Received); newest < 0 || age < newest {
				newest = age
			}
		}
		t.Logf("inbox: %d rows in %dms; Message-ID %d, ConversationID %d, sender SMTP %d, categorised %d, flag complete %d, replied %d; newest age %s",
			len(rows), ms(start), withID, withConv, withSMTP, withCat, flagged, repliedVerb, newest.Round(time.Minute))

		start = time.Now()
		sent, err := c.Sent(since)
		if err != nil {
			return err
		}
		t.Logf("sent: %d conversations in %dms", len(sent), ms(start))
		replied := 0
		for _, h := range rows {
			if at, ok := sent[h.ConversationID]; ok && at.After(h.Received) {
				replied++
			}
		}
		t.Logf("inbox rows with a later reply in Sent Items: %d", replied)

		start = time.Now()
		opened, to, cc, headers, previews, toMe := 0, 0, 0, 0, 0, 0
		for i, h := range rows {
			if i >= 10 {
				break
			}
			d, err := c.Details(h.EntryID)
			if err != nil {
				return err
			}
			opened++
			if len(d.To) > 0 {
				to++
			}
			for _, a := range d.To {
				if slices.Contains(me, a) {
					toMe++
					break
				}
			}
			if len(d.CC) > 0 {
				cc++
			}
			if d.Headers != "" {
				headers++
			}
			if d.Preview != "" {
				previews++
			}
		}
		if opened > 0 {
			t.Logf("details: %d opened in %dms (%dms each); with To %d (to me %d), CC %d, headers %d, preview %d",
				opened, ms(start), ms(start)/int64(opened), to, toMe, cc, headers, previews)
		}

		start = time.Now()
		found, inInbox := 0, 0
		for i, h := range rows {
			if i >= 5 {
				break
			}
			s, err := c.State(h.EntryID)
			if err != nil {
				return err
			}
			if s.Found {
				found++
			}
			if s.Folder == mailwatch.FolderInbox {
				inInbox++
			}
		}
		t.Logf("state: %d checked in %dms; found %d, in Inbox %d", min(5, len(rows)), ms(start), found, inInbox)
		return nil
	})
	t.Logf("total: %dms", ms(total))
	if errors.Is(err, mailwatch.ErrNotRunning) {
		t.Skip("Outlook (classic) is not running (and was not started)")
	}
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
}
