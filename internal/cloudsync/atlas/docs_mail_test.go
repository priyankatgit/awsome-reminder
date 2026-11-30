package atlas

import (
	"reflect"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"awesome-reminder/internal/cloudsync"
	"awesome-reminder/internal/settings"
)

func TestSharedMailRoundTrip(t *testing.T) {
	s := settings.Defaults("windows")
	s.Mail.CompanyDomains = []string{"mycompany.test"}
	s.Mail.Grace = 2 * time.Hour
	s.Calendar = settings.Calendar{HeadsUp: 0, SkipSolo: false, MorningBrief: true, MyDayMorning: false}
	s.Mail.Rules = append(s.Mail.Rules, settings.MailRule{Kind: settings.MailRuleSender, Value: "sales@shopname.com"})
	s.Mail.Projects = []settings.MailProject{{Key: "client-a.com", Tag: "alpha"}, {Key: "pat@gmail.com", Tag: "beta"}}
	at := time.UnixMilli(1_700_000_000_000).UTC()
	raw, err := bson.Marshal(sharedSet(cloudsync.SharedDoc{Shared: s.Shared(), UpdatedAt: at, UpdatedBy: "dev"}))
	if err != nil {
		t.Fatal(err)
	}
	got := decodeShared(raw)
	if !got.Shared.Mail.Equal(s.Shared().Mail) {
		t.Fatalf("mail:\n got %+v\nwant %+v", got.Shared.Mail, s.Shared().Mail)
	}
	if !reflect.DeepEqual(got.Shared.Mail.Projects, s.Mail.Projects) {
		t.Fatal("projects")
	}
	if got.Shared.Calendar != s.Shared().Calendar {
		t.Fatalf("calendar %+v", got.Shared.Calendar)
	}
	// An older device's document has no mail fields: zero grace marks it.
	old, _ := bson.Marshal(bson.D{{Key: "default_time", Value: "09:00"}})
	if d := decodeShared(old); d.Shared.Mail.Grace != 0 || d.Shared.Mail.Rules != nil {
		t.Fatalf("old doc mail = %+v", d.Shared.Mail)
	}
	if d := decodeShared(old); d.Shared.Calendar.HeadsUp != -1 {
		t.Fatalf("old doc calendar = %+v", d.Shared.Calendar)
	}
}
