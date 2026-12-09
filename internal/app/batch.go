// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func init() {
	application.RegisterEvent[BatchStatus]("batch")
}

type Batch struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	PostIDs   []string  `json:"postIds"`
	Paused    bool      `json:"paused"`
}

// BatchSchedule spreads the items of a batch over time, in the time zone Zone (an IANA name):
// interval (Start, then every Every minutes), daily (the times "HH:MM" of Times each day from Start), slots (the
// next free posting slot of each destination account) or manual (Manual[i] for item i).
type BatchSchedule struct {
	Mode   string       `json:"mode"`
	Zone   string       `json:"zone"`
	Start  time.Time    `json:"start"`
	Every  int          `json:"every"`
	Times  []string     `json:"times"`
	Manual []*time.Time `json:"manual"`
}

type NewBatch struct {
	Name     string         `json:"name"`
	Items    []NewPost      `json:"items"`
	Schedule *BatchSchedule `json:"schedule"`
}

type ItemProblems struct {
	Index    int       `json:"index"`
	Problems []Problem `json:"problems"`
}

// BatchError lists the problems of every item that cannot go out. Nothing of the batch was created.
type BatchError struct {
	Code  string         `json:"code"`
	Items []ItemProblems `json:"items"`
}

func (e *BatchError) Error() string {
	var lines []string
	for _, it := range e.Items {
		for _, p := range it.Problems {
			lines = append(lines, fmt.Sprintf("Item %d: %s", it.Index+1, p.Message))
		}
	}
	return "myna: " + strings.Join(lines, "\n")
}

type BatchTime struct {
	Index     int        `json:"index"`
	Target    string     `json:"target"`
	AccountID string     `json:"accountId"`
	At        *time.Time `json:"at"`
}

// PostingSlot is a weekly time an account posts at: Day is 0 for Sunday to 6 for Saturday, Time is "HH:MM".
type PostingSlot struct {
	Day  int    `json:"day"`
	Time string `json:"time"`
}

type PostingSlots struct {
	Zone  string        `json:"zone"`
	Slots []PostingSlot `json:"slots"`
}

type BatchStatus struct {
	Batch
	Status string         `json:"status"`
	Counts map[string]int `json:"counts"`
	Sent   int64          `json:"sent"`
	Total  int64          `json:"total"`
	ETA    int            `json:"eta"`
	NextAt *time.Time     `json:"nextAt"`
}

func (s *PostService) SetSlots(accountID string, slots PostingSlots) error {
	if _, err := time.LoadLocation(slots.Zone); err != nil || slots.Zone == "" {
		return errors.New("myna: choose a time zone")
	}
	for _, sl := range slots.Slots {
		if _, _, err := clock(sl.Time); err != nil || sl.Day < 0 || sl.Day > 6 {
			return errors.New("myna: a slot has a day from Sunday to Saturday and a time like 21:00")
		}
	}
	if _, err := s.platforms.account(accountID); err != nil {
		return err
	}
	return s.store.Put("slots/"+accountID, slots)
}

func (s *PostService) Slots(accountID string) (PostingSlots, error) {
	var slots PostingSlots
	_, err := s.store.Get("slots/"+accountID, &slots)
	return slots, err
}

func clock(hhmm string) (int, int, error) {
	h, m, ok := strings.Cut(hhmm, ":")
	hour, err1 := strconv.Atoi(h)
	minute, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("myna: %q is not a time like 21:00", hhmm)
	}
	return hour, minute, nil
}

// PreviewBatchSchedule returns the time each destination of each item gets, before anything is created.
func (s *PostService) PreviewBatchSchedule(n NewBatch) ([]BatchTime, error) {
	items, err := s.spread(n)
	if err != nil {
		return nil, err
	}
	var out []BatchTime
	for i, it := range items {
		for _, t := range it.Targets {
			at := cmp.Or(t.ScheduleAt, it.ScheduleAt)
			if t.After != "" {
				at = nil
			}
			out = append(out, BatchTime{Index: i, Target: t.ID, AccountID: t.AccountID, At: at})
		}
	}
	return out, nil
}

// spread applies the batch's schedule to copies of its items.
func (s *PostService) spread(n NewBatch) ([]NewPost, error) {
	items := slices.Clone(n.Items)
	for i := range items {
		items[i].Targets = slices.Clone(items[i].Targets)
	}
	sc := n.Schedule
	if sc == nil {
		return items, nil
	}
	loc, err := time.LoadLocation(sc.Zone)
	if err != nil || sc.Zone == "" {
		return nil, errors.New("myna: choose a time zone")
	}
	earliest := s.clock().Add(time.Minute)
	from := sc.Start
	if from.Before(earliest) {
		from = earliest
	}
	switch sc.Mode {
	case "interval":
		if sc.Every <= 0 {
			return nil, errors.New("myna: choose how many minutes go between posts")
		}
		for i := range items {
			at := sc.Start.Add(time.Duration(i*sc.Every) * time.Minute).UTC()
			items[i].ScheduleAt = &at
		}
	case "daily":
		times, err := dayTimes(sc.Times)
		if err != nil {
			return nil, err
		}
		next := slotTimes(from, loc, func(time.Weekday) [][2]int { return times })
		for i := range items {
			at := next()
			items[i].ScheduleAt = &at
		}
	case "slots":
		taken, err := s.takenSlots()
		if err != nil {
			return nil, err
		}
		nexts := map[string]func() time.Time{}
		for i := range items {
			for j := range items[i].Targets {
				t := &items[i].Targets[j]
				if t.After != "" {
					continue
				}
				next, ok := nexts[t.AccountID]
				if !ok {
					slots, err := s.Slots(t.AccountID)
					if err != nil {
						return nil, err
					}
					if next, err = accountSlots(slots, from); err != nil {
						return nil, err
					}
					nexts[t.AccountID] = next
				}
				for {
					at := next()
					if at.IsZero() {
						return nil, errors.New("myna: an account has no free posting slot in the next year")
					}
					if key := t.AccountID + at.Format(time.RFC3339); !taken[key] {
						taken[key] = true
						t.ScheduleAt = &at
						break
					}
				}
			}
		}
	case "manual":
		if len(sc.Manual) != len(items) {
			return nil, errors.New("myna: give a time for each item")
		}
		for i := range items {
			if sc.Manual[i] != nil {
				at := sc.Manual[i].UTC()
				items[i].ScheduleAt = &at
			}
		}
	default:
		return nil, errors.New("myna: choose how to spread the batch")
	}
	return items, nil
}

func dayTimes(list []string) ([][2]int, error) {
	if len(list) == 0 {
		return nil, errors.New("myna: give at least one time of day")
	}
	var out [][2]int
	for _, s := range list {
		h, m, err := clock(s)
		if err != nil {
			return nil, err
		}
		out = append(out, [2]int{h, m})
	}
	slices.SortFunc(out, func(a, b [2]int) int { return cmp.Compare(a[0]*60+a[1], b[0]*60+b[1]) })
	return out, nil
}

// slotTimes returns the next time of a weekly pattern on each call, from a given instant, for a year. Local times
// are built with time.Date, so a change to or from daylight saving time keeps the wall clock.
func slotTimes(from time.Time, loc *time.Location, day func(time.Weekday) [][2]int) func() time.Time {
	local := from.In(loc)
	d, i := 0, 0
	return func() time.Time {
		for d < 366 {
			date := time.Date(local.Year(), local.Month(), local.Day()+d, 0, 0, 0, 0, loc)
			times := day(date.Weekday())
			for i < len(times) {
				at := time.Date(date.Year(), date.Month(), date.Day(), times[i][0], times[i][1], 0, 0, loc)
				i++
				if !at.Before(from) {
					return at.UTC()
				}
			}
			d, i = d+1, 0
		}
		return time.Time{}
	}
}

func accountSlots(slots PostingSlots, from time.Time) (func() time.Time, error) {
	loc, err := time.LoadLocation(slots.Zone)
	if err != nil || len(slots.Slots) == 0 {
		return nil, errors.New("myna: an account has no posting slots. Set them in Accounts")
	}
	byDay := map[time.Weekday][][2]int{}
	for _, sl := range slots.Slots {
		h, m, err := clock(sl.Time)
		if err != nil {
			return nil, err
		}
		byDay[time.Weekday(sl.Day)] = append(byDay[time.Weekday(sl.Day)], [2]int{h, m})
	}
	for d := range byDay {
		slices.SortFunc(byDay[d], func(a, b [2]int) int { return cmp.Compare(a[0]*60+a[1], b[0]*60+b[1]) })
	}
	return slotTimes(from, loc, func(d time.Weekday) [][2]int { return byDay[d] }), nil
}

// takenSlots are the account and time of every post still to go out, so a queue never puts two in one slot.
func (s *PostService) takenSlots() (map[string]bool, error) {
	s.mu.Lock()
	posts, err := s.all()
	s.mu.Unlock()
	taken := map[string]bool{}
	for _, p := range posts {
		for _, t := range p.Targets {
			if t.ScheduleAt != nil && (t.Status == StatusWaiting || t.Status == StatusScheduled) {
				taken[t.AccountID+t.ScheduleAt.UTC().Format(time.RFC3339)] = true
			}
		}
	}
	return taken, err
}

// PublishBatch checks every item first and creates nothing when one is wrong. Then each item is a post of its own:
// one failing never stops the others.
func (s *PostService) PublishBatch(n NewBatch) (*BatchStatus, error) {
	return s.publishBatch(n, OriginWindow)
}

func (s *PostService) publishBatch(n NewBatch, origin string) (*BatchStatus, error) {
	device, err := s.device()
	if err != nil {
		return nil, err
	}
	if len(n.Items) == 0 {
		return nil, errors.New("myna: the batch is empty")
	}
	items, err := s.spread(n)
	if err != nil {
		return nil, err
	}
	now := s.clock()
	b := Batch{ID: randomID(), Name: cmp.Or(strings.TrimSpace(n.Name), "Batch of "+now.Format("2 Jan 15:04")), CreatedAt: now}
	posts := make([]Post, len(items))
	bad := BatchError{Code: "invalid_batch"}
	for i, it := range items {
		p, err := s.prepare(it, device, now)
		var pe *PublishError
		switch {
		case errors.As(err, &pe):
			bad.Items = append(bad.Items, ItemProblems{Index: i, Problems: pe.Problems})
		case err != nil:
			return nil, err
		}
		p.BatchID, p.CreatedAt, p.Origin = b.ID, now.Add(time.Duration(i)*time.Microsecond), origin
		p.Approval = s.approval(p, origin, now)
		posts[i] = p
		b.PostIDs = append(b.PostIDs, p.ID)
	}
	if len(bad.Items) > 0 {
		return nil, &bad
	}
	s.mu.Lock()
	err = s.store.Put("batch/"+b.ID, b)
	for i := range posts {
		if err == nil {
			err = s.save(&posts[i])
		}
	}
	st := s.batchStatus(b)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	s.work.Go(s.tick)
	return &st, nil
}

func (s *PostService) Batches() ([]BatchStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := s.store.List("batch")
	if err != nil {
		return nil, err
	}
	out := make([]BatchStatus, 0, len(raw))
	for _, r := range raw {
		var b Batch
		if err := json.Unmarshal(r, &b); err != nil {
			return nil, err
		}
		out = append(out, s.batchStatus(b))
	}
	slices.SortFunc(out, func(a, b BatchStatus) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out, nil
}

// batchStatus sums up the batch's posts. The caller holds s.mu.
func (s *PostService) batchStatus(b Batch) BatchStatus {
	st := BatchStatus{Batch: b, Counts: map[string]int{}}
	var speed float64
	for _, id := range b.PostIDs {
		var p Post
		if ok, _ := s.store.Get("post/"+id, &p); !ok {
			continue
		}
		for _, t := range p.Targets {
			st.Counts[t.Status]++
			if t.After == "" {
				for _, m := range p.Media {
					st.Total += m.Size
				}
				st.Sent += int64(t.Progress * float64(t.Total))
				if t.Status == StatusPublished || t.Status == StatusDraft || t.Status == StatusProcessing {
					st.Sent += max(0, mediaSize(p)-int64(t.Progress*float64(t.Total)))
				}
				speed += t.Speed
			}
			if at := cmp.Or(t.NextRun, t.ScheduleAt); at != nil && (t.Status == StatusScheduled || t.Status == StatusWaiting) &&
				(st.NextAt == nil || at.Before(*st.NextAt)) {
				st.NextAt = at
			}
		}
	}
	if speed > 0 {
		st.ETA = int(float64(st.Total-st.Sent) / speed)
	}
	c := st.Counts
	all := 0
	for _, n := range c {
		all += n
	}
	finished := c[StatusPublished] + c[StatusDraft] + c[StatusCancelled] + c[StatusRemoved]
	switch {
	case all > 0 && c[StatusCancelled] == all:
		st.Status = "cancelled"
	case c[StatusUploading]+c[StatusProcessing]+c[StatusPosting] > 0:
		st.Status = "running"
	case c[StatusFailed]+c[StatusBlocked] > 0:
		st.Status = "partlyFailed"
	case finished == all:
		st.Status = "done"
	case c[StatusScheduled] > 0:
		st.Status = "scheduled"
	default:
		st.Status = "queued"
	}
	return st
}

func mediaSize(p Post) int64 {
	var n int64
	for _, m := range p.Media {
		n += m.Size
	}
	return n
}

func (s *PostService) batch(id string) (Batch, error) {
	var b Batch
	ok, err := s.store.Get("batch/"+id, &b)
	if err == nil && !ok {
		err = errors.New("myna: no such batch")
	}
	return b, err
}

// PauseBatch holds the batch's uploads that have not started; Myna finishes those already running.
func (s *PostService) PauseBatch(id string, paused bool) error {
	s.mu.Lock()
	b, err := s.batch(id)
	if err == nil {
		b.Paused = paused
		err = s.store.Put("batch/"+id, b)
	}
	s.mu.Unlock()
	s.work.Go(s.tick)
	return err
}

func (s *PostService) PauseQueue(paused bool) error {
	s.mu.Lock()
	err := s.store.Put("queue", queueState{Paused: paused})
	s.mu.Unlock()
	s.work.Go(s.tick)
	emitEvent("queue", paused)
	return err
}

func (s *PostService) QueuePaused() bool {
	var q queueState
	s.store.Get("queue", &q)
	return q.Paused
}

type Ref struct {
	PostID   string `json:"postId"`
	TargetID string `json:"targetId"`
}

// BulkResult is done, skipped (nothing to do, with the reason) or failed (with the reason).
type BulkResult struct {
	PostID   string `json:"postId"`
	TargetID string `json:"targetId"`
	Result   string `json:"result"`
	Reason   string `json:"reason"`
}

func (s *PostService) refs(id string) ([]Ref, error) {
	b, err := s.batch(id)
	if err != nil {
		return nil, err
	}
	var out []Ref
	for _, pid := range b.PostIDs {
		var p Post
		if ok, _ := s.store.Get("post/"+pid, &p); ok {
			for _, t := range p.Targets {
				out = append(out, Ref{PostID: pid, TargetID: t.ID})
			}
		}
	}
	return out, nil
}

func (s *PostService) CancelBatch(ctx context.Context, id string) ([]BulkResult, error) {
	refs, err := s.refs(id)
	if err != nil {
		return nil, err
	}
	return s.BulkCancel(ctx, refs), nil
}

func (s *PostService) RetryBatch(id string) ([]BulkResult, error) {
	refs, err := s.refs(id)
	if err != nil {
		return nil, err
	}
	return s.BulkRetry(refs), nil
}

func (s *PostService) bulk(refs []Ref, skip func(t Target) string, do func(r Ref, t Target) error) []BulkResult {
	out := make([]BulkResult, 0, len(refs))
	for _, r := range refs {
		res := BulkResult{PostID: r.PostID, TargetID: r.TargetID, Result: "done"}
		_, t, err := s.get(r.PostID, r.TargetID)
		if err == nil {
			if reason := skip(t); reason != "" {
				res.Result, res.Reason = "skipped", reason
				out = append(out, res)
				continue
			}
			err = do(r, t)
		}
		if err != nil {
			res.Result, res.Reason = "failed", plain(err)
		}
		out = append(out, res)
	}
	return out
}

func (s *PostService) BulkCancel(ctx context.Context, refs []Ref) []BulkResult {
	return s.bulk(refs, func(t Target) string {
		switch t.Status {
		case StatusPublished, StatusDraft, StatusFailed, StatusCancelled, StatusRemoved:
			return "It has already finished."
		}
		return ""
	}, func(r Ref, _ Target) error { return s.Cancel(ctx, r.PostID, r.TargetID) })
}

// BulkRetry retries only what failed, including what was missed while Myna was closed.
func (s *PostService) BulkRetry(refs []Ref) []BulkResult {
	return s.bulk(refs, func(t Target) string {
		if t.Status != StatusFailed {
			return "Only failed posts are retried."
		}
		return ""
	}, func(r Ref, _ Target) error { return s.Retry(r.PostID, r.TargetID) })
}

// BulkRemove removes whole posts; the target IDs are not needed.
func (s *PostService) BulkRemove(refs []Ref) []BulkResult {
	out := make([]BulkResult, 0, len(refs))
	seen := map[string]bool{}
	for _, r := range refs {
		if seen[r.PostID] {
			continue
		}
		seen[r.PostID] = true
		res := BulkResult{PostID: r.PostID, Result: "done"}
		if err := s.Remove(r.PostID); err != nil {
			res.Result, res.Reason = "failed", plain(err)
		}
		out = append(out, res)
	}
	return out
}

// RescheduleBy moves each destination by minutes (negative moves it earlier).
func (s *PostService) RescheduleBy(ctx context.Context, refs []Ref, minutes int) []BulkResult {
	return s.bulk(refs, notReschedulable, func(r Ref, t Target) error {
		return s.Reschedule(ctx, r.PostID, r.TargetID, t.ScheduleAt.Add(time.Duration(minutes)*time.Minute))
	})
}

// RescheduleTo gives the destinations new times with a batch strategy, in the order given.
func (s *PostService) RescheduleTo(ctx context.Context, refs []Ref, schedule BatchSchedule) ([]BulkResult, error) {
	items := make([]NewPost, len(refs))
	for i, r := range refs {
		_, t, err := s.get(r.PostID, r.TargetID)
		if err != nil {
			t = Target{ID: r.TargetID}
		}
		items[i] = NewPost{Targets: []Target{{ID: t.ID, AccountID: t.AccountID}}}
	}
	spread, err := s.spread(NewBatch{Items: items, Schedule: &schedule})
	if err != nil {
		return nil, err
	}
	i := 0
	return s.bulk(refs, notReschedulable, func(r Ref, t Target) error {
		for ; i < len(refs) && refs[i] != r; i++ {
		}
		it := spread[i]
		at := cmp.Or(it.Targets[0].ScheduleAt, it.ScheduleAt)
		if at == nil {
			return errors.New("myna: no time for it")
		}
		return s.Reschedule(ctx, r.PostID, r.TargetID, *at)
	}), nil
}

func notReschedulable(t Target) string {
	switch {
	case t.After != "":
		return "A follow-up goes out after the post it follows."
	case t.ScheduleAt == nil:
		return "It has no time to move."
	case t.Status != StatusWaiting && t.Status != StatusScheduled:
		return "It has already gone out."
	}
	return ""
}
