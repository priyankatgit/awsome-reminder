package export

import (
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/model"
)

func TestMarkdownWaitingOnThem(t *testing.T) {
	david := model.Item{Text: "Waiting on David: confirm the go-live date", MailKind: model.MailKindAwaiting, Kind: model.KindReminder, DueAt: due("2026-12-01 09:00")}
	sam := model.Item{Text: "Waiting on Sam: send the logo", MailKind: model.MailKindAwaiting, Kind: model.KindReminder, DueAt: due("2026-12-02 09:00")}
	priya := model.Item{Text: "Reply to Priya: review", Reply: true}
	v := core.View{
		Waiting:  []core.PersonGroup{{Person: "Priya", Items: []model.Item{priya}}},
		Awaiting: []core.PersonGroup{{Person: "David Roe", Items: []model.Item{david}}, {Person: "Sam", Items: []model.Item{sam}}},
		Tags:     []core.TagGroup{{Tag: "inbox", Items: []model.Item{{Text: "read RFC"}}}},
	}
	want := "# Awesome Reminder\n" +
		"\n## Waiting on you\n- [ ] Reply to Priya: review\n" +
		"\n## Waiting on them\n" +
		"- [ ] Waiting on David: confirm the go-live date (due 2026-12-01 09:00)\n" +
		"- [ ] Waiting on Sam: send the logo (due 2026-12-02 09:00)\n" +
		"\n## #inbox\n- [ ] read RFC\n"
	if got := string(Markdown(v, time.UTC)); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if got := string(Markdown(core.View{}, time.UTC)); strings.Contains(got, "Waiting on them") {
		t.Fatalf("empty section written: %q", got)
	}
}
