// Package scheduler starts at most one turn per conversation. Only workers
// consume global slots; coordinators have independent capacity.
package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/eventstore"
)

const pendingUserBatchChunk = 256

// nonSchedulingEventTypes lists durable event types verified never to set
// conversations.pending_seq > 0, clear turn_id, or clear threads.stopped_reason.
// Batches containing only these events skip fill() instead of re-querying SQLite.
var nonSchedulingEventTypes = map[string]bool{
	"turn.started":                   true,
	"turn.step":                      true,
	"tool.finished":                  true,
	"turn.changed":                   true,
	"branch.changes_synced":          true,
	"research.step":                  true,
	"search.answered":                true,
	"conversation.compacted":         true,
	"conversation.instructions":      true,
	"conversation.model_fallback":    true,
	"conversation.wait_set":          true,
	"conversation.prompt_updated":    true,
	"conversation.results_cleared":   true,
	"conversation.feedback_reminder": true,
	"todo.updated":                   true,
	"message.edited":                 true,
	"message.reacted":                true,
	"artifact.created":               true,
	"artifact.revised":               true,
	"artifact.feedback_withdrawn":    true,
	"artifact.feedback_finished":     true,
	"pull_request.synced":            true,
	"workspace.opened":               true,
	"workspace.removed":              true,
	"workspace.repo.baseline":        true,
	"thread.created":                 true,
	"thread.renamed":                 true,
	"thread.model_set":               true,
	"thread.node.set":                true,
	"thread.references.set":          true,
	"thread.set_aside":               true,
	"thread.aside_due":               true,
	"thread.aside_ended":             true,
	"thread.reviewed":                true,
	"thread.reopened":                true,
	"project.created":                true,
	"project.renamed":                true,
	"project.references.set":         true,
	"project.mcp.set":                true,
	"project.settings.set":           true,
	"project.autopilot.paused":       true,
	"project.setup.noted":            true,
	"project.check.noted":            true,
	"autopilot.held":                 true,
	"attention.opened":               true,
	"attention.withdrawn":            true,
}

type pendingUserEntry struct {
	seq    int64
	isUser bool
}

const (
	DrainSafePoint = "safe-point"
	DrainTurn      = "turn"
)

type ActiveTurn struct {
	ConversationID string
	ProjectID      string
	Role           string
	Model          string
	Stateful       bool
	StartedAt      int64
}

var ErrCancelled = errors.New("cancelled")
var ErrInterrupted = errors.New("interrupted")

type Options struct {
	Repository *core.Repository
	// Run resolves the model and executes a turn. An error means the runner could
	// not record the failure itself; the scheduler then closes the turn as failed.
	Run              func(context.Context, core.ConversationView) error
	Slots            *int
	ReservedSlots    *int
	OnError          func(error)
	OnThreadStopped  func(string)
	OnThreadFinished func(threadID string, keepAsked bool)
}
type running struct {
	conversationID  string
	projectID, role string
	model           string
	stateful        bool
	startedAt       int64
	reserved        bool
	cancel          context.CancelCauseFunc
	done            chan struct{}
}
type Scheduler struct {
	options              Options
	mu                   sync.Mutex
	running              map[string]*running
	held                 map[string]int
	slots, reservedSlots int
	started, stopped     bool
	drainMode            string
	changed              chan struct{}
	onActiveChange       func(int)
	ctx                  context.Context
	cancel               context.CancelCauseFunc
	wake                 chan struct{}
	done                 chan struct{}
	turns                sync.WaitGroup
	pendingUser          map[string]pendingUserEntry
}

func New(options Options) (*Scheduler, error) {
	if options.Repository == nil || options.Run == nil {
		return nil, errors.New("scheduler repository and runner are required")
	}
	slots, reserved := 3, 1
	if options.Slots != nil {
		slots = *options.Slots
	}
	if options.ReservedSlots != nil {
		reserved = *options.ReservedSlots
	}
	if slots < 0 || reserved < 0 {
		return nil, errors.New("scheduler slots must not be negative")
	}
	return &Scheduler{options: options, running: map[string]*running{}, held: map[string]int{}, slots: slots, reservedSlots: reserved, changed: make(chan struct{}), wake: make(chan struct{}, 1), done: make(chan struct{}), pendingUser: map[string]pendingUserEntry{}}, nil
}
func (scheduler *Scheduler) broadcastChangeLocked() (func(int), int) {
	close(scheduler.changed)
	scheduler.changed = make(chan struct{})
	return scheduler.onActiveChange, len(scheduler.running)
}
func (scheduler *Scheduler) SetOnActiveChange(fn func(int)) {
	scheduler.mu.Lock()
	scheduler.onActiveChange = fn
	scheduler.mu.Unlock()
}
func (scheduler *Scheduler) report(err error) {
	if err != nil && scheduler.options.OnError != nil {
		scheduler.options.OnError(err)
	}
}
func (scheduler *Scheduler) signal() {
	select {
	case scheduler.wake <- struct{}{}:
	default:
	}
}
func (scheduler *Scheduler) SetSlots(slots, reserved int) error {
	if slots < 0 || reserved < 0 {
		return errors.New("scheduler slots must not be negative")
	}
	scheduler.mu.Lock()
	scheduler.slots, scheduler.reservedSlots = slots, reserved
	scheduler.mu.Unlock()
	scheduler.signal()
	return nil
}
func (scheduler *Scheduler) Start(ctx context.Context) error {
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	if scheduler.stopped {
		return errors.New("scheduler is stopped")
	}
	if scheduler.started {
		return nil
	}
	repo := scheduler.options.Repository
	wake, unsubscribe := repo.Store.Watch()
	seq, err := repo.Store.LastSeq(ctx)
	if err != nil {
		unsubscribe()
		return err
	}
	conversations, err := repo.ListRunningConversations(ctx)
	if err != nil {
		unsubscribe()
		return err
	}
	for _, conversation := range conversations {
		if conversation.Turn != nil {
			if err := repo.FinishTurn(ctx, conversation.ID, conversation.Turn.ID, "interrupted", domainerr.New("error.interrupted", nil)); err != nil {
				unsubscribe()
				return err
			}
		}
	}
	scheduler.ctx, scheduler.cancel = context.WithCancelCause(ctx)
	scheduler.started = true
	go scheduler.loop(wake, unsubscribe, seq)
	return nil
}
func (scheduler *Scheduler) loop(events <-chan struct{}, unsubscribe func(), seq int64) {
	defer func() {
		unsubscribe()
		scheduler.mu.Lock()
		scheduler.stopped = true
		clear(scheduler.held)
		for _, run := range scheduler.running {
			run.cancel(ErrInterrupted)
		}
		scheduler.mu.Unlock()
		scheduler.turns.Wait()
		close(scheduler.done)
	}()
	needFill := true
	for {
		for {
			var (
				relevant bool
				more     bool
				err      error
			)
			seq, relevant, more, err = scheduler.consumeBatch(seq)
			if err != nil {
				if scheduler.ctx.Err() == nil {
					scheduler.report(err)
				}
				return
			}
			if relevant {
				needFill = true
			}
			if !more {
				break
			}
		}
		if needFill {
			if err := scheduler.fill(); err != nil {
				if scheduler.ctx.Err() == nil {
					scheduler.report(err)
				}
				return
			}
			needFill = false
		}
		select {
		case <-scheduler.ctx.Done():
			return
		case _, ok := <-events:
			if !ok {
				return
			}
			select {
			case <-scheduler.wake:
				needFill = true
			default:
			}
		case <-scheduler.wake:
			needFill = true
		}
	}
}
func (scheduler *Scheduler) consume(seq int64) (int64, error) {
	next, _, _, err := scheduler.consumeBatch(seq)
	return next, err
}
func (scheduler *Scheduler) consumeBatch(seq int64) (int64, bool, bool, error) {
	events, err := scheduler.options.Repository.Store.Read(scheduler.ctx, eventstore.ReadOptions{AfterSeq: seq, Limit: 256})
	if err != nil {
		return seq, false, false, err
	}
	relevant := false
	for _, event := range events {
		if err := scheduler.handleEvent(event); err != nil {
			return seq, relevant, false, err
		}
		if !nonSchedulingEventTypes[event.Type] {
			relevant = true
		}
		seq = event.Seq
	}
	return seq, relevant, len(events) == 256, nil
}
func (scheduler *Scheduler) handleEvent(event eventstore.Event) error {
	switch event.Type {
	case "thread.stopped":
		var data struct {
			ThreadID string `json:"threadId"`
		}
		if err := json.Unmarshal(event.Data, &data); err != nil {
			return err
		}
		scheduler.Cancel(data.ThreadID)
		if scheduler.options.OnThreadStopped != nil {
			scheduler.options.OnThreadStopped(data.ThreadID)
		}
	case "branch.merged", "pull_request.closed", "thread.reviewed", "thread.completed":
		if scheduler.options.OnThreadFinished == nil {
			return nil
		}
		var data struct {
			ThreadID string `json:"threadId"`
		}
		if err := json.Unmarshal(event.Data, &data); err != nil {
			return err
		}
		scheduler.options.OnThreadFinished(data.ThreadID, false)
	case "thread.reported":
		if scheduler.options.OnThreadFinished == nil {
			return nil
		}
		var data struct {
			ThreadID string `json:"threadId"`
			Report   string `json:"report"`
		}
		if err := json.Unmarshal(event.Data, &data); err != nil {
			return err
		}
		switch data.Report {
		case "ready", "done", "failed", "blocked":
			scheduler.options.OnThreadFinished(data.ThreadID, data.Report == "ready")
		}
	}
	return nil
}
func (scheduler *Scheduler) workerSlotCountsLocked() (general, extra int) {
	for _, run := range scheduler.running {
		if run.role == "coordinator" {
			continue
		}
		if run.reserved {
			extra++
		} else {
			general++
		}
	}
	return general, extra
}

func (scheduler *Scheduler) dispatchLocked(conversation core.ConversationView, reserved bool) {
	runCtx, cancel := context.WithCancelCause(scheduler.ctx)
	run := &running{
		conversationID: conversation.ID,
		projectID:      conversation.ProjectID,
		role:           conversation.Role,
		startedAt:      time.Now().UnixMilli(),
		reserved:       reserved,
		cancel:         cancel,
		done:           make(chan struct{}),
	}
	scheduler.running[conversation.ID] = run
	scheduler.turns.Add(1)
	cb, count := scheduler.broadcastChangeLocked()
	scheduler.mu.Unlock()
	if cb != nil {
		cb(count)
	}
	go scheduler.launch(runCtx, conversation, run)
}

func (scheduler *Scheduler) prunePendingUserCache(pending []core.ConversationView) {
	if len(scheduler.pendingUser) == 0 {
		return
	}
	if len(pending) == 0 {
		clear(scheduler.pendingUser)
		return
	}
	live := make(map[string]int64, len(pending))
	for _, conv := range pending {
		live[conv.ID] = conv.PendingSeq
	}
	for id, entry := range scheduler.pendingUser {
		seq, ok := live[id]
		if !ok || seq != entry.seq {
			delete(scheduler.pendingUser, id)
		}
	}
}

func (scheduler *Scheduler) resolvePendingUserMessages(ctx context.Context, candidates []core.ConversationView) (map[string]bool, error) {
	result := make(map[string]bool, len(candidates))
	var uncached []core.ConversationView
	for _, conv := range candidates {
		if conv.PendingSeq > 0 {
			if entry, ok := scheduler.pendingUser[conv.ID]; ok && entry.seq == conv.PendingSeq {
				result[conv.ID] = entry.isUser
				continue
			}
		}
		uncached = append(uncached, conv)
	}
	if len(uncached) == 0 {
		return result, nil
	}
	repo := scheduler.options.Repository
	if repo.Store == nil || repo.Store.DB() == nil {
		for _, conv := range uncached {
			isUser, err := repo.PendingIsUserMessage(ctx, conv.ID)
			if err != nil {
				return nil, err
			}
			result[conv.ID] = isUser
			if conv.PendingSeq > 0 {
				scheduler.pendingUser[conv.ID] = pendingUserEntry{seq: conv.PendingSeq, isUser: isUser}
			}
		}
		return result, nil
	}
	db := repo.Store.DB()
	for start := 0; start < len(uncached); start += pendingUserBatchChunk {
		chunk := uncached[start:min(start+pendingUserBatchChunk, len(uncached))]
		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, len(chunk))
		for i, conv := range chunk {
			args[i] = conv.ID
		}
		query := `SELECT c.id, c.pending_seq,
			CASE WHEN c.pending_seq > 0 AND (
				EXISTS (
					SELECT 1 FROM transcript t
					JOIN messages m ON m.id = t.ref
					WHERE t.conversation_id = c.id AND t.seq = c.pending_seq AND t.kind = 'message' AND m.author = 'user'
				)
				OR EXISTS (
					SELECT 1 FROM transcript t
					WHERE t.conversation_id = c.id AND t.seq = c.pending_seq AND t.kind = 'note'
					  AND json_extract(t.payload, '$.type') IN ('answer', 'artifact-feedback', 'artifact-comment')
				)
				OR EXISTS (
					SELECT 1 FROM events e
					WHERE e.seq = c.pending_seq AND e.type = 'turn.requested'
				)
			) THEN 1 ELSE 0 END AS is_user
		FROM conversations c
		WHERE c.id IN (` + placeholders + `)`
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				id         string
				pendingSeq int64
				isUserInt  int
			)
			if err := rows.Scan(&id, &pendingSeq, &isUserInt); err != nil {
				rows.Close()
				return nil, err
			}
			isUser := isUserInt != 0
			result[id] = isUser
			if pendingSeq > 0 {
				scheduler.pendingUser[id] = pendingUserEntry{seq: pendingSeq, isUser: isUser}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return result, nil
}

func (scheduler *Scheduler) fill() error {
	repo := scheduler.options.Repository
	// A running turn may finish between the pending query and dispatch. The
	// query might see a pending message before that turn starts or settles it.
	// Skip every turn that owned its slot before the snapshot. Finishing the
	// run wakes the scheduler, which can then read the current pending state.
	scheduler.mu.Lock()
	if scheduler.drainMode != "" {
		scheduler.mu.Unlock()
		return nil
	}
	active := make(map[string]bool, len(scheduler.running))
	for id := range scheduler.running {
		active[id] = true
	}
	scheduler.mu.Unlock()
	pending, err := repo.ListPendingConversations(scheduler.ctx)
	if err != nil {
		return err
	}
	scheduler.prunePendingUserCache(pending)
	if len(pending) == 0 {
		return nil
	}
	var reservedCandidates []core.ConversationView
	for _, conversation := range pending {
		if active[conversation.ID] {
			continue
		}
		scheduler.mu.Lock()
		if scheduler.stopped || scheduler.drainMode != "" || scheduler.ctx.Err() != nil {
			scheduler.mu.Unlock()
			return nil
		}
		if scheduler.running[conversation.ID] != nil || scheduler.held[conversation.ProjectID] > 0 {
			scheduler.mu.Unlock()
			continue
		}
		if conversation.Role == "coordinator" {
			scheduler.dispatchLocked(conversation, false)
			continue
		}
		general, extra := scheduler.workerSlotCountsLocked()
		if general < scheduler.slots {
			scheduler.dispatchLocked(conversation, false)
			continue
		}
		canUseReserved := extra < scheduler.reservedSlots
		scheduler.mu.Unlock()
		if canUseReserved {
			reservedCandidates = append(reservedCandidates, conversation)
		}
	}
	if len(reservedCandidates) == 0 {
		return nil
	}
	userByID, err := scheduler.resolvePendingUserMessages(scheduler.ctx, reservedCandidates)
	if err != nil {
		return err
	}
	for _, conversation := range reservedCandidates {
		if !userByID[conversation.ID] {
			continue
		}
		scheduler.mu.Lock()
		if scheduler.stopped || scheduler.drainMode != "" || scheduler.ctx.Err() != nil {
			scheduler.mu.Unlock()
			return nil
		}
		if scheduler.running[conversation.ID] != nil || scheduler.held[conversation.ProjectID] > 0 {
			scheduler.mu.Unlock()
			continue
		}
		general, extra := scheduler.workerSlotCountsLocked()
		reserved := false
		if general >= scheduler.slots {
			if extra >= scheduler.reservedSlots {
				scheduler.mu.Unlock()
				break
			}
			reserved = true
		}
		scheduler.dispatchLocked(conversation, reserved)
	}
	return nil
}
func (scheduler *Scheduler) launch(ctx context.Context, conversation core.ConversationView, run *running) {
	defer func() {
		run.cancel(nil)
		scheduler.mu.Lock()
		delete(scheduler.running, conversation.ID)
		close(run.done)
		cb, count := scheduler.broadcastChangeLocked()
		scheduler.mu.Unlock()
		if cb != nil {
			cb(count)
		}
		scheduler.signal()
		scheduler.turns.Done()
	}()
	err := func() (err error) {
		defer func() {
			if cause := recover(); cause != nil {
				err = fmt.Errorf("turn panicked: %v", cause)
			}
		}()
		return scheduler.options.Run(ctx, conversation)
	}()
	if err == nil {
		return
	}
	if ctx.Err() == nil {
		scheduler.report(err)
	}
	// Cancellation still has to be recorded after the invocation's context ends.
	storeCtx := context.WithoutCancel(ctx)
	current, readErr := scheduler.options.Repository.GetConversation(storeCtx, conversation.ID)
	if readErr != nil {
		scheduler.report(readErr)
		return
	}
	outcome := "failed"
	failure := domainerr.New("error.modelRequest", map[string]any{"detail": err.Error()})
	var domain *domainerr.Error
	if errors.As(err, &domain) {
		failure = domain
	}
	if ctx.Err() != nil {
		outcome = "cancelled"
		failure = nil
		if errors.Is(context.Cause(ctx), ErrInterrupted) || scheduler.ctx.Err() != nil {
			outcome = "interrupted"
			failure = domainerr.New("error.interrupted", nil)
		}
	}
	if current.Turn != nil {
		scheduler.report(scheduler.options.Repository.FinishTurn(storeCtx, current.ID, current.Turn.ID, outcome, failure))
	} else if ctx.Err() != nil {
		scheduler.report(scheduler.options.Repository.CancelBeforeTurn(storeCtx, current.ID, outcome == "interrupted"))
	} else {
		scheduler.report(scheduler.options.Repository.FailBeforeTurn(storeCtx, current.ID, failure))
	}
}
func (scheduler *Scheduler) IsRunning(id string) bool {
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	return scheduler.running[id] != nil
}
func (scheduler *Scheduler) SetTurnModel(conversationID, model string, stateful bool) {
	scheduler.mu.Lock()
	if run := scheduler.running[conversationID]; run != nil {
		run.model = model
		run.stateful = stateful
	}
	scheduler.mu.Unlock()
}
func (scheduler *Scheduler) BeginDrain(mode string) {
	if mode != DrainTurn {
		mode = DrainSafePoint
	}
	scheduler.mu.Lock()
	scheduler.drainMode = mode
	cb, count := scheduler.broadcastChangeLocked()
	scheduler.mu.Unlock()
	if cb != nil {
		cb(count)
	}
}
func (scheduler *Scheduler) TryDrainIfIdle(mode string) bool {
	if mode != DrainTurn {
		mode = DrainSafePoint
	}
	scheduler.mu.Lock()
	if len(scheduler.running) > 0 {
		scheduler.mu.Unlock()
		return false
	}
	scheduler.drainMode = mode
	cb, count := scheduler.broadcastChangeLocked()
	scheduler.mu.Unlock()
	if cb != nil {
		cb(count)
	}
	return true
}
func (scheduler *Scheduler) CancelDrain() {
	scheduler.mu.Lock()
	was := scheduler.drainMode != ""
	scheduler.drainMode = ""
	var cb func(int)
	var count int
	if was {
		cb, count = scheduler.broadcastChangeLocked()
	}
	scheduler.mu.Unlock()
	if was {
		if cb != nil {
			cb(count)
		}
		scheduler.signal()
	}
}
func (scheduler *Scheduler) DrainMode() string {
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	return scheduler.drainMode
}
func (scheduler *Scheduler) IsDraining() bool {
	return scheduler.DrainMode() != ""
}
func (scheduler *Scheduler) ShouldSuspendStep() bool {
	return scheduler.DrainMode() == DrainSafePoint
}
func (scheduler *Scheduler) ActiveCount() int {
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	return len(scheduler.running)
}
func (scheduler *Scheduler) Active() []ActiveTurn {
	scheduler.mu.Lock()
	out := make([]ActiveTurn, 0, len(scheduler.running))
	for _, run := range scheduler.running {
		out = append(out, ActiveTurn{
			ConversationID: run.conversationID,
			ProjectID:      run.projectID,
			Role:           run.role,
			Model:          run.model,
			Stateful:       run.stateful,
			StartedAt:      run.startedAt,
		})
	}
	scheduler.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt != out[j].StartedAt {
			return out[i].StartedAt < out[j].StartedAt
		}
		return out[i].ConversationID < out[j].ConversationID
	})
	return out
}
func (scheduler *Scheduler) WaitIdle(ctx context.Context) error {
	for {
		scheduler.mu.Lock()
		if len(scheduler.running) == 0 {
			scheduler.mu.Unlock()
			return nil
		}
		ch := scheduler.changed
		scheduler.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}
func (scheduler *Scheduler) Cancel(id string) bool {
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	if run := scheduler.running[id]; run != nil {
		run.cancel(ErrCancelled)
		return true
	}
	return false
}
func (scheduler *Scheduler) HoldProject(ctx context.Context, id string) (func(), error) {
	scheduler.mu.Lock()
	scheduler.held[id]++
	ending := []<-chan struct{}{}
	for _, run := range scheduler.running {
		if run.projectID == id {
			run.cancel(ErrInterrupted)
			ending = append(ending, run.done)
		}
	}
	scheduler.mu.Unlock()
	var once sync.Once
	release := func() {
		once.Do(func() {
			scheduler.mu.Lock()
			if scheduler.held[id] > 1 {
				scheduler.held[id]--
			} else {
				delete(scheduler.held, id)
			}
			scheduler.mu.Unlock()
			scheduler.signal()
		})
	}
	for _, done := range ending {
		select {
		case <-ctx.Done():
			release()
			return nil, ctx.Err()
		case <-done:
		}
	}
	return release, nil
}
func (scheduler *Scheduler) Stop(ctx context.Context) error {
	scheduler.mu.Lock()
	if !scheduler.started {
		scheduler.stopped = true
		scheduler.mu.Unlock()
		return nil
	}
	scheduler.stopped = true
	scheduler.cancel(ErrInterrupted)
	for _, run := range scheduler.running {
		run.cancel(ErrInterrupted)
	}
	scheduler.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-scheduler.done:
		return nil
	}
}
