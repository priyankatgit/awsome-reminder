package app

import (
	"context"
	"errors"
	"log"
	"os"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"awesome-reminder/internal/ai"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/promise"
)

// EventAIStatus carries ai.Status whenever it changes (install progress,
// the switches, Remove).
const EventAIStatus = "ai:status"

func init() {
	application.RegisterEvent[ai.Status](EventAIStatus)
}

// SourceOutlook is the Source of items made from Outlook mail.
const SourceOutlook = "Outlook"

// AIService is the local AI backend for Settings › AI, My day and the
// details panel. Everything runs on this computer.
type AIService struct {
	m    *ai.Manager // also a promise.Confirmer, for when the Sent Items reader calls promise.Detect
	item func(id string) (model.Item, error)
	day  func() ([]string, error) // My day as compact lines (Service.dayLines)
}

// Status reports whether local AI is ready, downloadable or unsupported,
// with the two switches.
func (s *AIService) Status() ai.Status { return s.m.Status() }

// Install starts the download the user just agreed to; progress arrives as
// EventAIStatus.
func (s *AIService) Install() error { return s.m.Install() }

// CancelInstall stops a running download.
func (s *AIService) CancelInstall() { s.m.CancelInstall() }

// Remove deletes the AI engine and model.
func (s *AIService) Remove() error { return s.m.Remove() }

// SetCheckPromises saves "Use AI to check promises".
func (s *AIService) SetCheckPromises(on bool) error { return s.m.SetCheckPromises(on) }

// SetSummaries saves "Summaries".
func (s *AIService) SetSummaries(on bool) error { return s.m.SetSummaries(on) }

// SummarizeMyDay writes the My day brief from today's My day.
func (s *AIService) SummarizeMyDay(ctx context.Context) (string, error) {
	lines, err := s.day()
	if err != nil {
		return "", err
	}
	out, err := s.m.SummarizeDay(ctx, lines)
	return out, userErr(err)
}

// SummarizeItem summarizes the email behind an Outlook item in 2–4 bullets.
func (s *AIService) SummarizeItem(ctx context.Context, id string) ([]string, error) {
	it, err := s.item(id)
	if err != nil {
		return nil, err
	}
	if it.Source != SourceOutlook {
		return nil, errors.New("only items from Outlook email can be summarized")
	}
	text := strings.TrimSpace(it.Text + "\n\n" + it.Description)
	out, err := s.m.SummarizeEmail(ctx, text)
	return out, userErr(err)
}

// ServiceShutdown stops the engine and any download when the app quits.
func (s *AIService) ServiceShutdown() error {
	s.m.Close()
	return nil
}

// userErr turns ErrUnavailable into the sentence the UI shows.
func userErr(err error) error {
	if errors.Is(err, ai.ErrUnavailable) {
		return errors.New("Local AI is not set up, or summaries are off (Settings › AI)")
	}
	if err != nil {
		return errors.New(strings.TrimPrefix(err.Error(), "ai: "))
	}
	return nil
}

// registerAI binds AIService to app. dir is the AI folder (Layout.AI).
func registerAI(app *application.App, dir string, item func(id string) (model.Item, error), day func() ([]string, error)) *AIService {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("ai dir: %v", err)
	}
	s := &AIService{
		m: ai.NewManager(ai.Config{
			Dir:      dir,
			OnStatus: func(st ai.Status) { app.Event.Emit(EventAIStatus, st) },
		}),
		item: item,
		day:  day,
	}
	app.RegisterService(application.NewService(s))
	return s
}

// aiPromises is the local model as the promise reader uses it: usable when
// installed and "Use AI to check promises" is on.
type aiPromises struct{ m *ai.Manager }

func (a aiPromises) Usable() bool { st := a.m.Status(); return st.State == "ready" && st.CheckPromises }

func (a aiPromises) Confirm(ctx context.Context, subject string, sentences []string) ([]promise.Verdict, error) {
	return a.m.Confirm(ctx, subject, sentences)
}

func (a aiPromises) Delivers(ctx context.Context, what, email string) (bool, error) {
	return a.m.Delivers(ctx, what, email)
}
