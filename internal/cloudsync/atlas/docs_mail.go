package atlas

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"awesome-reminder/internal/settings"
)

// The client email watch's shared settings. Lists are written as arrays of
// small documents; the project map is an array of {key, tag} because domains
// contain dots, which a document key cannot.

func strsOut(s []string) []string { return append([]string{}, s...) }

func mailRulesOut(rules []settings.MailRule) bson.A {
	out := bson.A{}
	for _, r := range rules {
		out = append(out, bson.D{{Key: "kind", Value: r.Kind}, {Key: "value", Value: r.Value}, {Key: "built_in", Value: r.BuiltIn}})
	}
	return out
}

func mailProjectsOut(ps []settings.MailProject) bson.A {
	out := bson.A{}
	for _, p := range ps {
		out = append(out, bson.D{{Key: "key", Value: p.Key}, {Key: "tag", Value: p.Tag}})
	}
	return out
}

// rDocs reads an array of documents; nil when the field is missing.
func rDocs(r bson.Raw, k string) []bson.Raw {
	arr, ok := r.Lookup(k).ArrayOK()
	if !ok {
		return nil
	}
	vals, err := arr.Values()
	if err != nil {
		return nil
	}
	out := make([]bson.Raw, 0, len(vals))
	for _, v := range vals {
		if d, ok := v.DocumentOK(); ok {
			out = append(out, d)
		}
	}
	return out
}

func rMailRules(r bson.Raw) []settings.MailRule {
	docs := rDocs(r, "mail_rules")
	if docs == nil {
		return nil
	}
	out := make([]settings.MailRule, 0, len(docs))
	for _, d := range docs {
		out = append(out, settings.MailRule{Kind: rStr(d, "kind"), Value: rStr(d, "value"), BuiltIn: rBool(d, "built_in")})
	}
	return out
}

func rMailProjects(r bson.Raw) []settings.MailProject {
	docs := rDocs(r, "mail_projects")
	if docs == nil {
		return nil
	}
	out := make([]settings.MailProject, 0, len(docs))
	for _, d := range docs {
		out = append(out, settings.MailProject{Key: rStr(d, "key"), Tag: rStr(d, "tag")})
	}
	return out
}

// rCalendar reads the calendar settings; HeadsUp -1 when the document has
// none (from a device that predates them).
func rCalendar(r bson.Raw) settings.CalendarShared {
	if _, ok := r.Lookup("cal_heads_up_ms").AsInt64OK(); !ok {
		return settings.CalendarShared{HeadsUp: -1}
	}
	return settings.CalendarShared{
		HeadsUp: time.Duration(rInt(r, "cal_heads_up_ms")) * time.Millisecond, SkipSolo: rBool(r, "cal_skip_solo"),
		MorningBrief: rBool(r, "cal_morning_brief"), MyDayMorning: rBool(r, "cal_my_day_morning"),
	}
}

// rStrArrNil is rStrArr with an empty array read as nil (as the store does).
func rStrArrNil(r bson.Raw, k string) []string {
	if out := rStrArr(r, k); len(out) > 0 {
		return out
	}
	return nil
}
