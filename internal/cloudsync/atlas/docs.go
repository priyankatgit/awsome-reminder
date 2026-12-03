package atlas

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"awesome-reminder/internal/cloudsync"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/settings"
)

// Documents are written with $set of the known fields only (so fields added
// by anything else survive) and read leniently from bson.Raw: a field of the
// wrong type reads as its zero value, which core validation then rejects.

func dt(t time.Time) bson.DateTime { return bson.NewDateTimeFromTime(t) }

func dtPtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return dt(*t)
}

func leadsMs(l []time.Duration) any {
	if l == nil {
		return nil
	}
	out := make([]int64, len(l))
	for i, d := range l {
		out[i] = d.Milliseconds()
	}
	return out
}

func tagsOut(t []string) any {
	if t == nil {
		return nil
	}
	return append([]string{}, t...)
}

// itemSet is the $set document for an item.
func itemSet(it model.Item) bson.D {
	return bson.D{
		{Key: "kind", Value: string(it.Kind)}, {Key: "text", Value: it.Text}, {Key: "tags", Value: tagsOut(it.Tags)},
		{Key: "due_at", Value: dtPtr(it.DueAt)}, {Key: "tz", Value: it.TZ}, {Key: "rrule", Value: it.RRule},
		{Key: "lead_times", Value: leadsMs(it.LeadTimes)}, {Key: "status", Value: string(it.Status)},
		{Key: "done_at", Value: dtPtr(it.DoneAt)}, {Key: "snooze_until", Value: dtPtr(it.SnoozeUntil)},
		{Key: "created_at", Value: dt(it.CreatedAt)}, {Key: "updated_at", Value: dt(it.UpdatedAt)},
		{Key: "updated_by", Value: it.UpdatedBy}, {Key: "priority", Value: it.Priority},
		{Key: "description", Value: it.Description}, {Key: "reply", Value: it.Reply}, {Key: "owed_to", Value: it.OwedTo},
		{Key: "source", Value: it.Source}, {Key: "reply_outcome", Value: it.ReplyOutcome},
		{Key: "mail_key", Value: it.MailKey}, {Key: "mail_entry_id", Value: it.MailEntryID},
		{Key: "mail_conversation", Value: it.MailConversation}, {Key: "mail_from", Value: it.MailFrom},
		{Key: "mail_by_category", Value: it.MailByCategory}, {Key: "mail_found_by", Value: it.MailFoundBy},
		{Key: "mail_kind", Value: it.MailKind}, {Key: "mail_to", Value: tagsOut(it.MailTo)}, {Key: "mail_wrote_since", Value: dtPtr(it.MailWroteSince)},
		{Key: "sort_key", Value: int64(it.SortKey)},
	}
}

// attachmentSet is the $set document for an attachment; nil data is a
// tombstone and the caller adds $unset for data.
func attachmentSet(a model.Attachment, data []byte) bson.D {
	d := bson.D{
		{Key: "item_id", Value: a.ItemID}, {Key: "mime", Value: a.Mime}, {Key: "width", Value: int64(a.Width)},
		{Key: "height", Value: int64(a.Height)}, {Key: "bytes", Value: int64(a.Bytes)}, {Key: "sha256", Value: a.SHA256},
		{Key: "created_at", Value: dt(a.CreatedAt)}, {Key: "updated_at", Value: dt(a.UpdatedAt)},
		{Key: "updated_by", Value: a.UpdatedBy}, {Key: "deleted", Value: a.Deleted},
	}
	if data != nil {
		d = append(d, bson.E{Key: "data", Value: bson.Binary{Subtype: bson.TypeBinaryGeneric, Data: data}})
	}
	return d
}

// sharedSet is the $set document for the shared settings.
func sharedSet(d cloudsync.SharedDoc) bson.D {
	return bson.D{
		{Key: "lead_times", Value: leadsMs(d.Shared.LeadTimes)}, {Key: "default_time", Value: d.Shared.DefaultTime},
		{Key: "next_week_day", Value: d.Shared.NextWeekDay}, {Key: "next_week_time", Value: d.Shared.NextWeekTime},
		{Key: "work_days", Value: d.Shared.WorkDays}, {Key: "end_of_day", Value: d.Shared.EndOfDay},
		{Key: "end_of_day_sweep", Value: d.Shared.EndOfDaySweep},
		{Key: "push_enabled", Value: d.Shared.PushEnabled}, {Key: "push_server", Value: d.Shared.PushServer},
		{Key: "push_topic", Value: d.Shared.PushTopic}, {Key: "push_replies", Value: d.Shared.PushReplies},
		{Key: "push_hide_text", Value: d.Shared.PushHideText}, {Key: "push_grace_ms", Value: d.Shared.PushGrace.Milliseconds()},
		{Key: "mail_category", Value: d.Shared.Mail.Category}, {Key: "mail_company_domains", Value: strsOut(d.Shared.Mail.CompanyDomains)},
		{Key: "mail_grace_ms", Value: d.Shared.Mail.Grace.Milliseconds()}, {Key: "mail_rules", Value: mailRulesOut(d.Shared.Mail.Rules)},
		{Key: "mail_projects", Value: mailProjectsOut(d.Shared.Mail.Projects)}, {Key: "mail_promise_days", Value: int64(d.Shared.Mail.PromiseDays)},
		{Key: "cal_heads_up_ms", Value: d.Shared.Calendar.HeadsUp.Milliseconds()}, {Key: "cal_skip_solo", Value: d.Shared.Calendar.SkipSolo},
		{Key: "cal_morning_brief", Value: d.Shared.Calendar.MorningBrief}, {Key: "cal_my_day_morning", Value: d.Shared.Calendar.MyDayMorning},
		{Key: "updated_at", Value: dt(d.UpdatedAt)}, {Key: "updated_by", Value: d.UpdatedBy},
	}
}

// Lenient readers.

func rStr(r bson.Raw, k string) string {
	s, _ := r.Lookup(k).StringValueOK()
	return s
}

func rTime(r bson.Raw, k string) (time.Time, bool) {
	ms, ok := r.Lookup(k).DateTimeOK()
	if !ok {
		return time.Time{}, false
	}
	return time.UnixMilli(ms).UTC(), true
}

func rTimeZero(r bson.Raw, k string) time.Time {
	t, _ := rTime(r, k)
	return t
}

func rTimePtr(r bson.Raw, k string) *time.Time {
	t, ok := rTime(r, k)
	if !ok {
		return nil
	}
	return &t
}

func rInt(r bson.Raw, k string) int {
	n, _ := r.Lookup(k).AsInt64OK()
	return int(n)
}

func rBool(r bson.Raw, k string) bool {
	b, _ := r.Lookup(k).BooleanOK()
	return b
}

func rID(r bson.Raw) string {
	v := r.Lookup("_id")
	if s, ok := v.StringValueOK(); ok {
		return s
	}
	if v.Type == 0 {
		return ""
	}
	return v.String()
}

func rTags(r bson.Raw) []string { return rStrArr(r, "tags") }

func rStrArr(r bson.Raw, k string) []string {
	arr, ok := r.Lookup(k).ArrayOK()
	if !ok {
		return nil
	}
	vals, err := arr.Values()
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if s, ok := v.StringValueOK(); ok {
			out = append(out, s)
		}
	}
	return out
}

func rLeads(r bson.Raw) []time.Duration {
	arr, ok := r.Lookup("lead_times").ArrayOK()
	if !ok {
		return nil
	}
	vals, err := arr.Values()
	if err != nil {
		return nil
	}
	out := make([]time.Duration, 0, len(vals))
	for _, v := range vals {
		if n, ok := v.AsInt64OK(); ok {
			out = append(out, time.Duration(n)*time.Millisecond)
		}
	}
	return out
}

func decodeItem(r bson.Raw) model.Item {
	return model.Item{
		ID: rID(r), Kind: model.Kind(rStr(r, "kind")), Text: rStr(r, "text"), Tags: rTags(r),
		DueAt: rTimePtr(r, "due_at"), TZ: rStr(r, "tz"), RRule: rStr(r, "rrule"), LeadTimes: rLeads(r),
		Status: model.Status(rStr(r, "status")), DoneAt: rTimePtr(r, "done_at"), SnoozeUntil: rTimePtr(r, "snooze_until"),
		CreatedAt: rTimeZero(r, "created_at"), UpdatedAt: rTimeZero(r, "updated_at"), UpdatedBy: rStr(r, "updated_by"),
		Priority: rStr(r, "priority"), Description: rStr(r, "description"),
		Reply: rBool(r, "reply"), OwedTo: rStr(r, "owed_to"), Source: rStr(r, "source"), ReplyOutcome: rStr(r, "reply_outcome"),
		MailKey: rStr(r, "mail_key"), MailEntryID: rStr(r, "mail_entry_id"), MailConversation: rStr(r, "mail_conversation"),
		MailFrom: rStr(r, "mail_from"), MailByCategory: rBool(r, "mail_by_category"), MailFoundBy: rStr(r, "mail_found_by"),
		MailKind: rStr(r, "mail_kind"), MailTo: rStrArrNil(r, "mail_to"), MailWroteSince: rTimePtr(r, "mail_wrote_since"),
		SortKey: rInt(r, "sort_key"),
	}
}

func decodeAttachment(r bson.Raw) cloudsync.RemoteAttachment {
	var data []byte
	if _, b, ok := r.Lookup("data").BinaryOK(); ok {
		data = append([]byte{}, b...)
	}
	return cloudsync.RemoteAttachment{
		Attachment: model.Attachment{
			ID: rID(r), ItemID: rStr(r, "item_id"), Mime: rStr(r, "mime"), SHA256: rStr(r, "sha256"),
			Width: rInt(r, "width"), Height: rInt(r, "height"), Bytes: rInt(r, "bytes"),
			CreatedAt: rTimeZero(r, "created_at"), UpdatedAt: rTimeZero(r, "updated_at"), UpdatedBy: rStr(r, "updated_by"),
			Deleted: rBool(r, "deleted"),
		},
		Data: data,
	}
}

func decodeShared(r bson.Raw) *cloudsync.SharedDoc {
	return &cloudsync.SharedDoc{
		Shared: settings.Shared{
			LeadTimes: rLeads(r), DefaultTime: rStr(r, "default_time"),
			NextWeekDay: rStr(r, "next_week_day"), NextWeekTime: rStr(r, "next_week_time"),
			WorkDays: rStrArr(r, "work_days"), EndOfDay: rStr(r, "end_of_day"), EndOfDaySweep: rBool(r, "end_of_day_sweep"),
			PushEnabled: rBool(r, "push_enabled"), PushServer: rStr(r, "push_server"), PushTopic: rStr(r, "push_topic"),
			PushReplies: rBool(r, "push_replies"), PushHideText: rBool(r, "push_hide_text"),
			PushGrace: time.Duration(rInt(r, "push_grace_ms")) * time.Millisecond,
			Mail: settings.MailShared{
				Category: rStr(r, "mail_category"), CompanyDomains: rStrArr(r, "mail_company_domains"),
				Grace: time.Duration(rInt(r, "mail_grace_ms")) * time.Millisecond,
				Rules: rMailRules(r), Projects: rMailProjects(r), PromiseDays: rInt(r, "mail_promise_days"),
			},
			Calendar: rCalendar(r),
		},
		UpdatedAt: rTimeZero(r, "updated_at"), UpdatedBy: rStr(r, "updated_by"),
	}
}
