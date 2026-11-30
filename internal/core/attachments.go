package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"
	"golang.org/x/image/webp"

	"awesome-reminder/internal/model"
	"awesome-reminder/internal/store"
)

// Errors returned by the attachment operations.
var (
	ErrNotWebP         = errors.New("image must be WebP")
	ErrImageTooLarge   = errors.New("image too large after compression (max 2 MB)")
	ErrBadAttachmentID = errors.New("bad attachment id")
	ErrNotText         = errors.New("text attachment must be UTF-8 (max 2 MB)")
)

// Attachment types. Images are WebP; a meeting transcript is Markdown.
const (
	MimeWebP     = "image/webp"
	MimeMarkdown = "text/markdown"
)

// attFile is the file name of an attachment: its ID plus the extension of
// its type.
func attFile(id, mime string) string {
	if mime == MimeMarkdown {
		return id + ".md"
	}
	return id + ".webp"
}

const (
	maxAttachmentBytes = 2 << 20
	unreferencedTTL    = 7 * 24 * time.Hour
	deletedItemTTL     = 30 * 24 * time.Hour
)

var attachmentIDRe = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)

// Detail is an item with its live attachments, for the details panel.
type Detail struct {
	Item        model.Item         `json:"item"`
	Attachments []model.Attachment `json:"attachments"`
}

// SetAttachmentDir sets where image files live. It is created on first add.
func (c *Core) SetAttachmentDir(dir string) {
	c.mu.Lock()
	c.attDir = dir
	c.mu.Unlock()
}

func (c *Core) attachmentDir() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.attDir
}

// AddAttachment stores a WebP image for an item. It starts out unreferenced;
// SetDescription clears that once the description mentions it.
func (c *Core) AddAttachment(itemID string, data []byte) (model.Attachment, error) {
	cfg, err := checkWebP(data)
	if err != nil {
		return model.Attachment{}, err
	}
	if _, err := c.st.Get(itemID); err != nil {
		return model.Attachment{}, fmt.Errorf("item %s: %w", itemID, err)
	}
	dir := c.attachmentDir()
	if dir == "" {
		return model.Attachment{}, errors.New("attachment directory not set")
	}
	id := ulid.Make().String()
	sum := sha256.Sum256(data)
	return c.addAttachment(itemID, dir, model.Attachment{
		ID: id, ItemID: itemID, Mime: MimeWebP, SHA256: hex.EncodeToString(sum[:]),
		Width: cfg.Width, Height: cfg.Height, Bytes: len(data),
	}, data)
}

// AddTextAttachment stores a Markdown file (a meeting transcript) for an
// item. Like an image it starts out unreferenced until the description
// links it as att:<id>.
func (c *Core) AddTextAttachment(itemID string, data []byte) (model.Attachment, error) {
	if err := checkText(data); err != nil {
		return model.Attachment{}, err
	}
	if _, err := c.st.Get(itemID); err != nil {
		return model.Attachment{}, fmt.Errorf("item %s: %w", itemID, err)
	}
	dir := c.attachmentDir()
	if dir == "" {
		return model.Attachment{}, errors.New("attachment directory not set")
	}
	sum := sha256.Sum256(data)
	return c.addAttachment(itemID, dir, model.Attachment{
		ID: ulid.Make().String(), ItemID: itemID, Mime: MimeMarkdown, SHA256: hex.EncodeToString(sum[:]), Bytes: len(data),
	}, data)
}

// addAttachment writes the file of a, then its row (stamped now).
func (c *Core) addAttachment(itemID, dir string, a model.Attachment, data []byte) (model.Attachment, error) {
	path := filepath.Join(dir, attFile(a.ID, a.Mime))
	if err := writeFileAtomic(path, data); err != nil {
		return model.Attachment{}, err
	}
	err := c.write(func() error {
		if _, err := c.st.Get(itemID); err != nil {
			return fmt.Errorf("item %s: %w", itemID, err)
		}
		now := c.now().UTC()
		a.CreatedAt, a.UpdatedAt, a.UpdatedBy, a.UnreferencedSince = now, now, c.st.DeviceID(), &now
		return c.st.PutAttachment(a)
	})
	if err != nil {
		os.Remove(path)
		return model.Attachment{}, err
	}
	return a, nil
}

// checkText validates a text attachment: UTF-8, at most 2 MB.
func checkText(data []byte) error {
	if len(data) > maxAttachmentBytes || !utf8.Valid(data) {
		return ErrNotText
	}
	return nil
}

// SetLocalOnly sets the per-device policy that keeps attachments of some
// types off the sync (fn reports whether a type stays here); nil syncs all.
func (c *Core) SetLocalOnly(fn func(mime string) bool) {
	c.mu.Lock()
	c.localOnly = fn
	c.mu.Unlock()
}

func (c *Core) isLocalOnly(mime string) bool {
	c.mu.Lock()
	fn := c.localOnly
	c.mu.Unlock()
	return fn != nil && fn(mime)
}

// RequeueAttachments queues every attachment of a type for push again (the
// local-only policy for it was just lifted), then notifies listeners so
// sync runs.
func (c *Core) RequeueAttachments(mime string) error {
	if err := c.st.EnqueueAttachments(mime); err != nil {
		return err
	}
	c.changed()
	return nil
}

// AttachmentText returns the content of a live text attachment.
func (c *Core) AttachmentText(id string) (string, error) {
	path, err := c.AttachmentPath(id)
	if err != nil {
		return "", err
	}
	if filepath.Ext(path) != ".md" {
		return "", fmt.Errorf("attachment %s is not text: %w", id, store.ErrNotFound)
	}
	b, err := os.ReadFile(path)
	return string(b), err
}

// checkWebP validates image bytes: WebP, at most 2 MB.
func checkWebP(data []byte) (image.Config, error) {
	cfg, err := webp.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return cfg, ErrNotWebP
	}
	if len(data) > maxAttachmentBytes {
		return cfg, ErrImageTooLarge
	}
	return cfg, nil
}

// writeFileAtomic writes data to a temp file beside path, then renames it.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".att-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// SetDescription saves the Markdown description and updates which of the
// item's attachments are still referenced as att:<id>.
func (c *Core) SetDescription(id, md string) (model.Item, error) {
	return c.mutate(id, func(it *model.Item, now time.Time) error {
		it.Description = md
		atts, err := c.st.ListAttachments(id)
		if err != nil {
			return err
		}
		for _, a := range atts {
			referenced := strings.Contains(md, "att:"+a.ID)
			if referenced == (a.UnreferencedSince == nil) {
				continue
			}
			var since *time.Time
			if !referenced {
				t := now
				since = &t
			}
			// UnreferencedSince is local: no new stamp, nothing to push.
			if err := c.st.SetAttachmentUnreferenced(a.ID, since); err != nil {
				return err
			}
		}
		return nil
	})
}

// ItemDetail returns an item with its attachments.
func (c *Core) ItemDetail(id string) (Detail, error) {
	it, err := c.st.Get(id)
	if err != nil {
		return Detail{}, fmt.Errorf("item %s: %w", id, err)
	}
	atts, err := c.st.ListAttachments(id)
	if err != nil {
		return Detail{}, err
	}
	return Detail{Item: it, Attachments: atts}, nil
}

// AttachmentPath returns the file path of a live attachment.
func (c *Core) AttachmentPath(id string) (string, error) {
	if !attachmentIDRe.MatchString(id) {
		return "", ErrBadAttachmentID
	}
	a, err := c.st.GetAttachment(id)
	if err != nil {
		return "", err
	}
	if a.Deleted {
		return "", fmt.Errorf("attachment %s: %w", id, store.ErrNotFound)
	}
	path := filepath.Join(c.attachmentDir(), attFile(id, a.Mime))
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("attachment %s: %w", id, store.ErrNotFound)
	}
	return path, nil
}

// SweepAttachments tombstones attachments unreferenced for over 7 days or
// whose item has been deleted for over 30 days, and removes their files. It
// returns how many it swept.
func (c *Core) SweepAttachments() (int, error) {
	n := 0
	c.opMu.Lock()
	err := func() error {
		all, err := c.st.AllAttachments()
		if err != nil {
			return err
		}
		now := c.now().UTC()
		dir := c.attachmentDir()
		var errs []error
		for _, a := range all {
			if a.Deleted || !c.sweepable(a, now) {
				continue
			}
			// Remove the file first; a failed removal leaves the row live so a
			// later sweep retries it.
			if dir != "" {
				if err := os.Remove(filepath.Join(dir, attFile(a.ID, a.Mime))); err != nil && !errors.Is(err, os.ErrNotExist) {
					errs = append(errs, err)
					continue
				}
			}
			a.Deleted, a.UpdatedAt, a.UpdatedBy = true, nextStamp(now, a.UpdatedAt), c.st.DeviceID()
			if err := c.st.PutAttachment(a); err != nil {
				errs = append(errs, err)
				continue
			}
			n++
		}
		return errors.Join(errs...)
	}()
	c.opMu.Unlock()
	if n > 0 {
		c.changed()
	}
	return n, err
}

func (c *Core) sweepable(a model.Attachment, now time.Time) bool {
	if a.UnreferencedSince != nil && now.Sub(*a.UnreferencedSince) > unreferencedTTL {
		return true
	}
	it, err := c.st.Get(a.ItemID)
	if err != nil {
		return false
	}
	// A deleted item's UpdatedAt is when it was deleted.
	return it.Status == model.StatusDeleted && now.Sub(it.UpdatedAt) > deletedItemTTL
}
