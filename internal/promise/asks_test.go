package promise

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

// askConf answers per sentence from a table keyed by a fragment of it.
type askConf struct{ by map[string]Verdict }

func (c askConf) Confirm(_ context.Context, _ string, sents []string) ([]Verdict, error) {
	out := make([]Verdict, len(sents))
	for i, s := range sents {
		for frag, v := range c.by {
			if strings.Contains(s, frag) {
				out[i] = v
			}
		}
	}
	return out, nil
}

var askSent = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

func TestDetectAllAsksFirstAsk(t *testing.T) {
	c := askConf{by: map[string]Verdict{
		"go-live":  {Ask: true, What: "confirm the go-live date"},
		"the logs": {Ask: true, What: "send the logs"},
	}}
	_, asks, err := DetectAllAsks(context.Background(), c, "s", "Could you confirm the go-live date? Please send the logs.", askSent, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(asks) != 1 || asks[0].What != "confirm the go-live date" {
		t.Fatalf("asks: %+v", asks)
	}
}

func TestDetectAllAsksDropsFiller(t *testing.T) {
	for _, body := range []string{
		"Let me know if you have any questions.",
		"Feel free to reach out.",
		"Please let me know.",
		"Let us know if you need anything else.",
		"Let me know if there are any issues.",
		"Don't hesitate to call me.",
	} {
		for _, what := range []string{"let me know", ""} {
			c := askConf{by: map[string]Verdict{body[:6]: {Ask: true, What: what}}}
			_, asks, err := DetectAllAsks(context.Background(), c, "s", body, askSent, Options{})
			if err != nil || len(asks) != 0 {
				t.Errorf("%q (what %q): %+v %v", body, what, asks, err)
			}
		}
	}
}

func TestDetectAllAsksKeepsRealAsk(t *testing.T) {
	c := askConf{by: map[string]Verdict{"go-live": {Ask: true, What: "let me know the go-live date"}}}
	_, asks, _ := DetectAllAsks(context.Background(), c, "s", "Please let me know the go-live date.", askSent, Options{})
	if len(asks) != 1 {
		t.Fatalf("asks: %+v", asks)
	}
}

func TestDetectAllAsksEmptyWhat(t *testing.T) {
	c := askConf{by: map[string]Verdict{"Can you": {Ask: true}}}
	_, asks, _ := DetectAllAsks(context.Background(), c, "s", "Can you confirm the venue and the catering and the start time for the offsite please?", askSent, Options{})
	if len(asks) != 1 || len(strings.Fields(asks[0].What)) != 12 {
		t.Fatalf("asks: %+v", asks)
	}
}

func TestDetectAllAsksWithPromise(t *testing.T) {
	c := askConf{by: map[string]Verdict{
		"send the deck": {IsPromise: true, What: "send the deck", WhenPhrase: "tomorrow"},
		"venue":         {Ask: true, What: "confirm the venue"},
	}}
	cands, asks, err := DetectAllAsks(context.Background(), c, "s", "I'll send the deck tomorrow. Can you confirm the venue?", askSent, Options{})
	if err != nil || len(cands) != 1 || len(asks) != 1 {
		t.Fatalf("%+v %+v %v", cands, asks, err)
	}
}

func TestDetectAllUnchangedByAsks(t *testing.T) {
	c := askConf{by: map[string]Verdict{
		"send the deck": {IsPromise: true, What: "send the deck", WhenPhrase: "tomorrow"},
		"venue":         {Ask: true, What: "confirm the venue"},
	}}
	body := "I'll send the deck tomorrow. Can you confirm the venue?"
	a, _, _ := DetectAllAsks(context.Background(), c, "s", body, askSent, Options{})
	b, err := DetectAll(context.Background(), c, "s", body, askSent, Options{})
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("%+v vs %+v (%v)", a, b, err)
	}
}

func TestDetectAllAsksNilConfirmer(t *testing.T) {
	_, asks, err := DetectAllAsks(context.Background(), nil, "s", "Can you confirm the venue?", askSent, Options{})
	if err != nil || asks != nil {
		t.Fatalf("%+v %v", asks, err)
	}
}
