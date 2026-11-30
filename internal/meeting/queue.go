package meeting

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"awesome-reminder/internal/voice"
)

// Job states.
const (
	JobRecording    = "recording" // capture running (or the app died during it)
	JobQueued       = "queued"
	JobTranscribing = "transcribing"
	JobFiled        = "filed" // transcript attached and description written; only the audio is left
)

// Job is one recorded meeting on its way to a task. It lives in
// <meeting>/sessions/<id>/job.json next to its WAV segments, so a job
// survives a restart (and a move of the data folder: files are base names).
type Job struct {
	ID      string    `json:"id"`
	Subject string    `json:"subject"` // "" = DefaultSubject
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	State   string    `json:"state"`
	ItemID  string    `json:"itemId"` // the meeting task, once filed
	// TranscriptID is the attached transcript.md, once attached (so a retry
	// never attaches it twice).
	TranscriptID string   `json:"transcriptId"`
	Me           []string `json:"me"` // segment files, in order
	Others       []string `json:"others"`
	// Done holds the pieces of each transcribed segment (by file name),
	// timed from the segment's start.
	Done map[string][]voice.Piece `json:"done"`
	// Fails counts failed attempts per segment; a segment that keeps
	// failing is given up (left empty) after maxFails.
	Fails    map[string]int `json:"fails"`
	Progress int            `json:"progress"` // percent
	// Outcomes are kept once found, so a retry never runs the model again;
	// each due action's TaskID records its own task.
	Outcomes *Outcomes `json:"outcomes"`
	// OutcomeFails counts failed attempts at the outcomes; after maxFails
	// the promise rules are used.
	OutcomeFails int `json:"outcomeFails"`
}

const (
	jobFile   = "job.json"
	keptFile  = "kept.json"
	maxFails  = 3
	keepFor   = 7 * 24 * time.Hour
	retryWait = 2 * time.Minute
)

// Transcriber is voice.Manager's long transcription.
type Transcriber interface {
	TranscribeLong(ctx context.Context, wavPath string, onProgress func(done, total time.Duration)) ([]voice.Piece, error)
}

// Items is what the queue needs from the list (core, in the app).
type Items interface {
	// AddMeetingTask files a task (text not parsed) with the given ID and
	// returns it; an item with that ID already there is kept as it is.
	AddMeetingTask(id, text string, tags []string, due *time.Time, description string) (string, error)
	// Description returns an item's description; ok is false once it is
	// deleted (or gone). err is a failure to read it (try again later).
	Description(id string) (md string, ok bool, err error)
	SetDescription(id, md string) error
	// AddTranscript attaches transcript.md and returns the attachment ID.
	AddTranscript(id string, md []byte) (string, error)
}

// OutcomeExtractor turns the script of a meeting that started at start into
// outcomes (Extractor: the local AI, else the promise rules). An error
// means "try again later". nil: the task gets the transcript and AINote.
type OutcomeExtractor interface {
	Extract(ctx context.Context, start time.Time, lines []Line) (Outcomes, error)
	// Rules is the outcomes without the model, the last resort when
	// Extract keeps failing.
	Rules(lines []Line) Outcomes
}

// StatusExtracting is the task's status line while the outcomes are found.
const StatusExtracting = "_Transcribing… done · finding action items_"

// QueueStatus is what Settings and the tray show about transcription.
type QueueStatus struct {
	Pending  int    `json:"pending"`  // jobs waiting or running
	Current  string `json:"current"`  // the running job ("" if none)
	Progress int    `json:"progress"` // its percent
	Paused   string `json:"paused"`   // why it waits ("" if it does not)
}

// QueueConfig configures a Queue.
type QueueConfig struct {
	Dir         string // the meeting folder
	Transcriber Transcriber
	Items       Items
	Config      func() Config
	Extractor   OutcomeExtractor // nil: no outcomes (the AI note instead)
	Now         func() time.Time
	OnStatus    func(QueueStatus)
	// OnFiled is told when a job is done (filed, or dropped with its task).
	OnFiled func(id string)
	Retry   time.Duration // wait after a failed attempt (default 2 min)
}

// Queue transcribes recorded meetings one at a time, oldest first, and
// files their tasks. Jobs on disk are picked up again by Run.
type Queue struct {
	c    QueueConfig
	kick chan struct{}

	mu     sync.Mutex
	status QueueStatus
}

// NewQueue returns a stopped queue.
func NewQueue(c QueueConfig) *Queue {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Retry == 0 {
		c.Retry = retryWait
	}
	return &Queue{c: c, kick: make(chan struct{}, 1)}
}

func (q *Queue) sessionsDir() string { return filepath.Join(q.c.Dir, "sessions") }
func (q *Queue) keptDir() string     { return filepath.Join(q.c.Dir, "kept") }

// SessionDir is where a session's files live.
func (q *Queue) SessionDir(id string) string { return filepath.Join(q.sessionsDir(), id) }

// SaveJob writes a job's job.json.
func (q *Queue) SaveJob(j Job) error {
	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(q.SessionDir(j.ID), jobFile), b)
}

// Add queues a finished recording and wakes the worker.
func (q *Queue) Add(j Job) error {
	j.State = JobQueued
	if err := q.SaveJob(j); err != nil {
		return err
	}
	// The call is over: the task no longer says "Recording".
	if j.ItemID != "" && q.c.Items != nil {
		q.progress(j.ItemID, ProgressDescription(0))
	}
	q.Kick()
	return nil
}

// Kick wakes the worker (a job was added, or voice became ready).
func (q *Queue) Kick() {
	select {
	case q.kick <- struct{}{}:
	default:
	}
}

// Status reports the queue.
func (q *Queue) Status() QueueStatus {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.status
}

func (q *Queue) setStatus(fn func(*QueueStatus)) {
	q.mu.Lock()
	fn(&q.status)
	st := q.status
	q.mu.Unlock()
	if q.c.OnStatus != nil {
		q.c.OnStatus(st)
	}
}

// pending loads every job on disk not yet done, oldest first. A job still
// "recording" is one the app died during (or is recording now: skip
// names it).
func (q *Queue) pending(skip string) []Job {
	ents, _ := os.ReadDir(q.sessionsDir())
	var jobs []Job
	for _, e := range ents {
		if !e.IsDir() || e.Name() == skip {
			continue
		}
		b, err := os.ReadFile(filepath.Join(q.sessionsDir(), e.Name(), jobFile))
		if err != nil {
			continue
		}
		var j Job
		if json.Unmarshal(b, &j) != nil || j.ID != e.Name() {
			log.Printf("meeting: ignoring unreadable job in %s", e.Name())
			continue
		}
		if j.State == JobRecording {
			// Crashed mid-recording: the segments on disk are what there is.
			j.Me, j.Others = q.segmentsOnDisk(j.ID, StreamMe), q.segmentsOnDisk(j.ID, StreamOthers)
			if j.End.IsZero() {
				j.End = j.Start.Add(q.recordedLen(j))
			}
		}
		jobs = append(jobs, j)
	}
	slices.SortFunc(jobs, func(a, b Job) int { return a.Start.Compare(b.Start) })
	return jobs
}

func (q *Queue) segmentsOnDisk(id, stream string) []string {
	m, _ := filepath.Glob(filepath.Join(q.SessionDir(id), stream+"-*.wav"))
	slices.Sort(m)
	for i := range m {
		m[i] = filepath.Base(m[i])
	}
	return m
}

// recordedLen estimates a job's length from its segment sizes.
func (q *Queue) recordedLen(j Job) time.Duration {
	var longest time.Duration
	for _, stream := range [][]string{j.Me, j.Others} {
		var d time.Duration
		for _, f := range stream {
			d += q.segLen(j.ID, f)
		}
		longest = max(longest, d)
	}
	return longest
}

func (q *Queue) segLen(id, file string) time.Duration {
	st, err := os.Stat(filepath.Join(q.SessionDir(id), file))
	if err != nil || st.Size() <= wavHeader {
		return 0
	}
	return time.Duration(st.Size()-wavHeader) * time.Second / (2 * Rate)
}

// Run works the queue until ctx ends: jobs left on disk first, then each
// added one. recording reports the session being captured now (its job is
// not touched); nil means none.
func (q *Queue) Run(ctx context.Context, recording func() string) {
	q.sweepKept()
	for {
		cur := ""
		if recording != nil {
			cur = recording()
		}
		jobs := q.pending(cur)
		q.setStatus(func(s *QueueStatus) { s.Pending = len(jobs) })
		wait := time.Duration(0)
		if len(jobs) > 0 {
			if err := q.process(ctx, jobs[0]); err != nil {
				if ctx.Err() != nil {
					return
				}
				wait = q.c.Retry
			}
			q.setStatus(func(s *QueueStatus) { s.Current, s.Progress = "", 0 })
			if wait == 0 {
				continue
			}
		}
		var timer <-chan time.Time
		if wait > 0 {
			timer = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-q.kick:
		case <-timer:
		}
	}
}

// process transcribes and files one job. An error means "try again later"
// (it is saved, and the task says why it is paused).
func (q *Queue) process(ctx context.Context, j Job) error {
	if j.Done == nil {
		j.Done = map[string][]voice.Piece{}
	}
	if j.Fails == nil {
		j.Fails = map[string]int{}
	}
	if j.State == JobFiled {
		return q.finish(j) // only the audio was left (a crash or a locked file)
	}
	j.State = JobTranscribing
	title := TaskText(j.Subject, j.Start.In(time.Local))
	q.setStatus(func(s *QueueStatus) { s.Current, s.Progress, s.Paused = j.ID, j.Progress, "" })

	// The task first, so the user sees the meeting at once. It takes the
	// job's ID, so a crash before job.json records it cannot make a second.
	if j.ItemID != "" {
		// Filed when recording started (or by an earlier attempt): its status
		// line says where it is now, also after a crash mid-recording.
		q.progress(j.ItemID, ProgressDescription(j.Progress))
	}
	if j.ItemID == "" {
		id, err := q.c.Items.AddMeetingTask(j.ID, title, []string{Tag}, nil, ProgressDescription(0))
		if err != nil {
			log.Printf("meeting: file task: %v", err)
			return err
		}
		j.ItemID = id
		if err := q.SaveJob(j); err != nil {
			return err
		}
	}
	// gone reports a deleted task; a failure to read it is returned (the
	// job is retried, never dropped for a passing store error).
	gone := func() (bool, error) {
		_, ok, err := q.c.Items.Description(j.ItemID)
		if err != nil {
			log.Printf("meeting: read task: %v", err)
		}
		return !ok && err == nil, err
	}
	itemGone := false

	segs := append(append([]string(nil), j.Me...), j.Others...)
	lens := make([]time.Duration, len(segs))
	var total time.Duration
	for i, f := range segs {
		lens[i] = q.segLen(j.ID, f)
		total += lens[i]
	}
	var before time.Duration // audio of the segments done so far
	lastPct := j.Progress
	runStart, runFrom, lastLine := q.c.Now(), time.Duration(-1), ""
	for i, f := range segs {
		if _, done := j.Done[f]; done {
			before += lens[i]
			continue
		}
		g, err := gone()
		if err != nil {
			return err
		}
		if itemGone = g; itemGone {
			break
		}
		if runFrom < 0 {
			runFrom = before // the audio done before this run (a resumed job)
		}
		pieces, err := q.c.Transcriber.TranscribeLong(ctx, filepath.Join(q.SessionDir(j.ID), f), func(d, _ time.Duration) {
			if total <= 0 {
				return
			}
			// Every chunk (about 30 s of audio), in 1 % steps, with the time left
			// at the speed measured so far: a long meeting on a big model
			// otherwise looks stuck at 0 %.
			done := before + d
			pct := int(done * 100 / total)
			left := time.Duration(-1)
			if ran := done - runFrom; ran >= 30*time.Second {
				left = time.Duration(float64(total-done) * float64(q.c.Now().Sub(runStart)) / float64(ran))
			}
			line := ProgressLeftDescription(pct, left)
			if pct < 100 && line != lastLine {
				lastPct, lastLine = pct, line
				q.setStatus(func(s *QueueStatus) { s.Progress = pct })
				q.progress(j.ItemID, line)
			}
		})
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, voice.ErrBadWAV):
			log.Printf("meeting: segment unreadable, skipped: %v", err)
			pieces = nil
		case err != nil:
			j.Fails[f]++
			why := "the speech engine failed; retrying"
			if errors.Is(err, voice.ErrNotReady) {
				why = "set up Voice in Settings to transcribe"
				j.Fails[f] = 0 // waiting for the user, not failing
			}
			log.Printf("meeting: transcribe segment (attempt %d): %v", j.Fails[f], err)
			if j.Fails[f] < maxFails {
				j.Progress = lastPct
				_ = q.SaveJob(j)
				q.setStatus(func(s *QueueStatus) { s.Paused = why })
				q.progress(j.ItemID, PausedDescription(lastPct, why))
				return err
			}
			pieces = nil // given up: the rest still gets filed
		}
		if pieces == nil {
			pieces = []voice.Piece{}
		}
		j.Done[f] = pieces
		before += lens[i]
		j.Progress = lastPct
		if err := q.SaveJob(j); err != nil {
			return err
		}
	}

	if !itemGone {
		g, err := gone()
		if err != nil {
			return err
		}
		itemGone = g
	}
	if itemGone {
		log.Printf("meeting: task deleted before its transcript was ready; dropping the recording")
	} else if err := q.file(ctx, &j, title); err != nil {
		return err
	}
	return q.finish(j)
}

// pieces is a stream's pieces timed from the recording's start.
func pieces(j Job, files []string) []voice.Piece {
	var out []voice.Piece
	for i, f := range files {
		off := time.Duration(i) * SegmentLen
		for _, p := range j.Done[f] {
			out = append(out, voice.Piece{Start: off + p.Start, Text: p.Text})
		}
	}
	return out
}

// file attaches the transcript (once: its ID is saved at once) and writes
// the final description, then marks the job filed.
func (q *Queue) file(ctx context.Context, j *Job, title string) error {
	lines := Merge(j.Start.In(time.Local), pieces(*j, j.Me), pieces(*j, j.Others))
	attID := j.TranscriptID
	if len(lines) > 0 && attID == "" {
		var err error
		if attID, err = q.c.Items.AddTranscript(j.ItemID, []byte(TranscriptMarkdown(title, lines))); err != nil {
			log.Printf("meeting: attach transcript: %v", err)
			return err
		}
		j.TranscriptID = attID
		if err := q.SaveJob(*j); err != nil {
			return err
		}
	}
	if q.c.Extractor != nil && len(lines) > 0 && j.Outcomes == nil {
		q.progress(j.ItemID, StatusExtracting)
		o, err := q.c.Extractor.Extract(ctx, j.Start, lines)
		if err != nil {
			if ctx.Err() != nil {
				return err
			}
			j.OutcomeFails++
			log.Printf("meeting: outcomes (attempt %d): %v", j.OutcomeFails, err)
			if j.OutcomeFails < maxFails {
				_ = q.SaveJob(*j)
				why := "local AI failed; retrying"
				q.setStatus(func(s *QueueStatus) { s.Paused = why })
				q.progress(j.ItemID, PausedDescription(100, why))
				return err
			}
			o = q.c.Extractor.Rules(lines) // given up on the model for this meeting
		}
		j.Outcomes = &o
		if err := q.SaveJob(*j); err != nil {
			return err
		}
	}
	aiNote := q.c.Extractor == nil
	outcomes := ""
	if o := j.Outcomes; o != nil {
		aiNote = o.FromRules
		if err := q.actionTasks(j, title); err != nil {
			return err
		}
		outcomes = OutcomesMarkdown(*o, time.Local)
	}
	desc := FinalDescription(attID, j.End.Sub(j.Start), len(lines), aiNote)
	if outcomes != "" {
		desc = outcomes + "\n\n" + desc
	}
	cur, _, err := q.c.Items.Description(j.ItemID)
	if err != nil {
		return err
	}
	// Filing again (a crash after the description was written): the same
	// final text is already at the top; replace it, never stack a copy.
	if t := strings.TrimSpace(cur); strings.HasPrefix(t, desc) {
		cur = strings.TrimSpace(strings.TrimPrefix(t, desc))
	}
	if err := q.c.Items.SetDescription(j.ItemID, replaceStatus(cur, desc)); err != nil {
		log.Printf("meeting: final description: %v", err)
		return err
	}
	j.State = JobFiled
	if err := q.SaveJob(*j); err != nil {
		log.Printf("meeting: save job: %v", err)
	}
	log.Printf("meeting: filed a %v meeting with %d transcript line(s)", j.End.Sub(j.Start).Round(time.Minute), len(lines))
	return nil
}

// actionTasks files each of my action items with a due date as its own
// #meeting task, linked back to the meeting task. The IDs come from the job,
// so a retry finds the tasks it already made.
func (q *Queue) actionTasks(j *Job, title string) error {
	o := j.Outcomes
	changed := false
	for i := range o.Mine {
		a := &o.Mine[i]
		if a.Due == nil || a.TaskID != "" {
			continue
		}
		desc := fmt.Sprintf("From [%s](item:%s)", strings.NewReplacer("[", "(", "]", ")").Replace(title), j.ItemID)
		id, err := q.c.Items.AddMeetingTask(actionTaskID(j.ID, i, j.Start), a.What, []string{Tag}, a.Due, desc)
		if err != nil {
			log.Printf("meeting: file action item: %v", err)
			return err
		}
		a.TaskID, changed = id, true
	}
	if changed {
		log.Printf("meeting: filed action item task(s)")
		return q.SaveJob(*j)
	}
	return nil
}

// actionTaskID is the ULID of a job's i-th action task: the meeting's start
// as its time, and its randomness from the job ID and i, so it is the same
// on every attempt.
func actionTaskID(jobID string, i int, start time.Time) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", jobID, i)))
	id, err := ulid.New(ulid.Timestamp(start), bytes.NewReader(sum[:]))
	if err != nil {
		return ulid.Make().String()
	}
	return id.String()
}

// progress updates the task's status line, unless the user has replaced
// the description since (then their text is left alone until the end).
func (q *Queue) progress(itemID, line string) {
	cur, ok, err := q.c.Items.Description(itemID)
	if err != nil || !ok || !isStatus(cur) {
		return
	}
	if err := q.c.Items.SetDescription(itemID, line); err != nil {
		log.Printf("meeting: progress: %v", err)
	}
}

// isStatus reports a description that is only our status line.
func isStatus(md string) bool {
	md = strings.TrimSpace(md)
	return (strings.HasPrefix(md, "_Transcribing…") || strings.HasPrefix(md, "_● Recording")) && !strings.Contains(md, "\n")
}

// replaceStatus puts final in place of the status line; text the user
// wrote meanwhile is kept below it.
// Lines of ours at the top of a description (a status line, or an earlier
// final block) are replaced, never stacked.
func replaceStatus(cur, final string) string {
	lines := strings.Split(strings.TrimSpace(cur), "\n")
	i := 0
	for i < len(lines) {
		l := strings.TrimSpace(lines[i])
		if l == "" || strings.HasPrefix(l, "_Transcribing…") || strings.HasPrefix(l, "_● Recording") || strings.HasPrefix(l, "_Transcribed ·") ||
			strings.HasPrefix(l, "_No speech was transcribed") || strings.HasPrefix(l, "[Transcript](att:") || l == AINote {
			i++
			continue
		}
		break
	}
	rest := strings.TrimSpace(strings.Join(lines[i:], "\n"))
	if rest == "" {
		return final
	}
	return final + "\n\n" + rest
}

// finish deletes the job's audio, or keeps it for 7 days.
func (q *Queue) finish(j Job) error {
	if q.c.OnFiled != nil {
		defer q.c.OnFiled(j.ID)
	}
	dir := q.SessionDir(j.ID)
	if q.c.Config != nil && q.c.Config().KeepAudio {
		dst := filepath.Join(q.keptDir(), j.ID)
		if err := os.MkdirAll(q.keptDir(), 0o755); err == nil {
			// Move first: a crash before the rename leaves a job that is
			// finished again; one after leaves kept audio the sweep knows.
			if err := os.Rename(dir, dst); err == nil {
				b, _ := json.Marshal(map[string]time.Time{"at": q.c.Now()})
				_ = os.WriteFile(filepath.Join(dst, keptFile), b, 0o644)
				os.Remove(filepath.Join(dst, jobFile))
				return nil
			}
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		log.Printf("meeting: delete audio: %v", err)
		return err
	}
	return nil
}

// orphanAge: a session folder without job.json this old is left over from
// a crash (a recording writes its job.json before any audio).
const orphanAge = 10 * time.Minute

// sweepKept deletes kept audio older than 7 days, and session folders that
// have no job.json (so no audio lingers that nothing would ever delete).
func (q *Queue) sweepKept() {
	if ents, err := os.ReadDir(q.sessionsDir()); err == nil {
		for _, e := range ents {
			dir := filepath.Join(q.sessionsDir(), e.Name())
			if _, err := os.Stat(filepath.Join(dir, jobFile)); !errors.Is(err, os.ErrNotExist) {
				continue
			}
			if st, err := os.Stat(dir); err == nil && q.c.Now().Sub(st.ModTime()) > orphanAge {
				if err := os.RemoveAll(dir); err != nil {
					log.Printf("meeting: delete orphaned audio: %v", err)
				}
			}
		}
	}
	ents, _ := os.ReadDir(q.keptDir())
	for _, e := range ents {
		dir := filepath.Join(q.keptDir(), e.Name())
		var k struct{ At time.Time }
		b, err := os.ReadFile(filepath.Join(dir, keptFile))
		if err == nil {
			_ = json.Unmarshal(b, &k)
		}
		if k.At.IsZero() || q.c.Now().Sub(k.At) > keepFor {
			if err := os.RemoveAll(dir); err != nil {
				log.Printf("meeting: delete kept audio: %v", err)
			}
		}
	}
}

// Status lines while the meeting is still recording.
const (
	StatusRecording     = "_● Recording_"
	StatusRecordingLive = "_● Recording · live transcript below_"
)

// StartTask files the meeting's task as soon as recording starts (with
// the job's ID, so the queue finds it after the call) and records it in
// job.json.
func (q *Queue) StartTask(j *Job, live bool) error {
	if q.c.Items == nil {
		return errors.New("no list to file the task in")
	}
	status := StatusRecording
	if live {
		status = StatusRecordingLive
	}
	title := TaskText(j.Subject, j.Start.In(time.Local))
	id, err := q.c.Items.AddMeetingTask(j.ID, title, []string{Tag}, nil, status)
	if err != nil {
		return err
	}
	j.ItemID = id
	return q.SaveJob(*j)
}
