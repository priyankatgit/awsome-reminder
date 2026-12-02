package promise

import "testing"

// fixture is one hand-written, made-up sentence from a sent email. Names
// and details are invented; nothing here comes from real mail.
type fixture struct {
	text    string
	promise bool   // the user promised to do something
	phrase  string // expected WhenPhrase when promise ("" = none said)
	// miss marks a sentence the rules are known to get wrong; the test
	// checks that exactly these miss, so the list below stays honest.
	miss bool
}

// Known misses (2 of 75):
//   - "It will be ready by Friday." is the user's promise in practice, but
//     its subject is "it", not "I/we"; the rules only take first-person
//     commitments, by design (precision over recall). The model can catch it.
//   - "Our team will send the revised SOW on Monday." is the same case with
//     "our team" as the subject.
var fixtures = []fixture{
	// Promises with a time phrase.
	{text: "I'll get back to you by EOD.", promise: true, phrase: "by EOD"},
	{text: "Will send the access details tomorrow.", promise: true, phrase: "tomorrow"},
	{text: "We will share the revised quote early next week.", promise: true, phrase: "early next week"},
	{text: "Let me check with the team and get back to you by Friday.", promise: true, phrase: "by Friday"},
	{text: "Thanks Alex, will revert by end of day.", promise: true, phrase: "by end of day"},
	{text: "I will look into the login issue and update you in a couple of days.", promise: true, phrase: "in a couple of days"},
	{text: "I'm going to send the draft contract on Monday.", promise: true, phrase: "on Monday"},
	{text: "Noted, will confirm the delivery date by COB tomorrow.", promise: true, phrase: "by COB tomorrow"},
	{text: "I'll circle back next week with the numbers.", promise: true, phrase: "next week"},
	{text: "We'll have the fix deployed later this week.", promise: true, phrase: "later this week"},
	{text: "I shall send the signed copy by 3pm.", promise: true, phrase: "by 3pm"},
	{text: "I will be sharing the deck by Thursday.", promise: true, phrase: "by Thursday"},
	{text: "Sure, I'll follow up with finance and let you know by tomorrow.", promise: true, phrase: "by tomorrow"},
	{text: "Let me dig into the logs and revert tomorrow morning.", promise: true, phrase: "tomorrow"},
	{text: "By EOD I will send you the updated invoice.", promise: true, phrase: "By EOD"},
	{text: "As discussed on Monday, I'll send the proposal tomorrow.", promise: true, phrase: "tomorrow"},
	{text: "I will try to finish the report by the end of the week.", promise: true, phrase: "by the end of the week"},
	{text: "We will do the needful by EOD today.", promise: true, phrase: "by EOD today"},
	{text: "I'll ping you in 2 hours once the build is done.", promise: true, phrase: "in 2 hours"},
	{text: "I will need to check with Sam and get back to you by Tue.", promise: true, phrase: "by Tue"},
	{text: "I'll send over the test results in a few days.", promise: true, phrase: "in a few days"},
	{text: "Happy to help. I'll share the setup guide this week.", promise: true, phrase: "this week"},
	{text: "I'll check if the build passed and confirm by noon.", promise: true, phrase: "by noon"},
	{text: "Thank you, I'll take a look and revert by 5 p.m.", promise: true, phrase: "by 5pm"},
	{text: "I'll let you know by EOD whether the slot works.", promise: true, phrase: "by EOD"},
	{text: "We'll get the corrected invoice to you by Wednesday.", promise: true, phrase: "by Wednesday"},
	{text: "I will definitely send the minutes tonight.", promise: true, phrase: "tonight"},
	{text: "It will be ready by Friday.", promise: true, phrase: "by Friday", miss: true},
	{text: "Our team will send the revised SOW on Monday.", promise: true, phrase: "on Monday", miss: true},

	// Promises without a time phrase (kept by Find; Detect needs the model).
	{text: "I'll get back to you on this.", promise: true},
	{text: "Will check and update you shortly.", promise: true},
	{text: "Will get back once I hear from the vendor.", promise: true},
	{text: "I will raise a ticket with the hosting provider.", promise: true},
	{text: "Let me find out and get back to you.", promise: true},
	// "lets me" is a common slip for "let me" in quick replies.
	{text: "ok lets me check and provide more detail on that.", promise: true},
	{text: "Lets me check with the team and revert by Friday.", promise: true, phrase: "by Friday"},

	// Polite filler.
	{text: "Will do."},
	{text: "Sure, will do!"},
	{text: "Will do, thanks."},
	{text: "Let me know if you need anything else."},
	{text: "Please let us know your availability."},
	{text: "Happy to help."},
	{text: "I will keep you posted."},
	{text: "I'll be in touch."},
	{text: "Ok, I will let you know."},
	{text: "Let me know by EOD if that works."},

	// Questions and conditionals.
	{text: "Will you send the signed copy by Friday?"},
	{text: "Can you share the logs tomorrow?"},
	{text: "Will you be joining the call tomorrow"},
	{text: "If needed, I will arrange a call next week."},
	{text: "I'll send the extra licences if you need them."},
	{text: "Once you send the details, I will review them."},
	{text: "Can we meet tomorrow at 10am?"},

	// Other people's promises, quoted back.
	{text: "You mentioned you'll send the contract by Friday."},
	{text: "Sam will share the invoice tomorrow."},
	{text: "As per your note, you will send the files on Monday."},
	{text: "They'll confirm the venue next week."},
	{text: "Sam confirmed that we will receive the hardware on Friday."},
	{text: "Thanks for confirming you will send the PO by Monday."},
	{text: "Jordan said he will check and will send the logs tomorrow."},

	// Not commitments.
	{text: "I'll be out of office tomorrow."},
	{text: "We will be closed on Monday for the holiday."},
	{text: "I won't be able to join the call tomorrow."},
	{text: "I will not be available next week."},
	{text: "I'll talk to you tomorrow."},
	{text: "I will join the call at 3pm."},
	{text: "I will look forward to your reply."},
	{text: "Hope we will close this by Friday."},
	{text: "I'll leave the decision to you."},
	{text: "I'll keep that in mind."},
	{text: "We'll go with option B."},
	{text: "I'll take that as a yes."},

	// Close to the filler and non-commitment rules, but promises.
	{text: "I'll go ahead and send the invoice today.", promise: true, phrase: "today"},
	{text: "I'll pass it on to the support team by tomorrow.", promise: true, phrase: "by tomorrow"},
	{text: "I think I'll have the numbers by Monday.", promise: false},
}

func TestFixtures(t *testing.T) {
	sentOn, opt := testSent(t)
	if len(fixtures) < 40 {
		t.Fatalf("only %d fixtures, want at least 40", len(fixtures))
	}
	correct := 0
	for _, f := range fixtures {
		cands := Find(f.text, sentOn, opt)
		ok := (len(cands) > 0) == f.promise
		if ok && f.promise && cands[0].WhenPhrase != f.phrase {
			ok = false
		}
		if ok {
			correct++
		}
		if ok == f.miss {
			got := "no candidate"
			if len(cands) > 0 {
				got = "candidate, phrase " + quote(cands[0].WhenPhrase) + ", what " + quote(cands[0].What)
			}
			if f.miss {
				t.Errorf("known miss now passes, update the list: %q (%s)", f.text, got)
			} else {
				t.Errorf("miss: %q: got %s, want promise=%v phrase %q", f.text, got, f.promise, f.phrase)
			}
		}
	}
	rate := float64(correct) / float64(len(fixtures))
	t.Logf("fixtures: %d/%d correct (%.1f%%)", correct, len(fixtures), 100*rate)
	if rate < 0.9 {
		t.Errorf("accuracy %.1f%%, want at least 90%%", 100*rate)
	}
}

func quote(s string) string { return `"` + s + `"` }
