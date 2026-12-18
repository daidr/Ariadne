package agentruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daidr/Ariadne/internal/fsutil"
	"github.com/daidr/Ariadne/internal/jsonutil"
	"github.com/daidr/Ariadne/sdk"
	"github.com/google/uuid"
)

type SessionOptions struct {
	DataDir           string
	Context           context.Context
	Now               func() time.Time
	Quiet, Idle, Reap time.Duration
	DisableQuiet      bool
	MaxIdle           int
}
type Sessions struct {
	mu           sync.Mutex
	kind         Kind
	options      SessionOptions
	root         string
	pool         map[string]*session
	pendingUsage map[string]Usage
	checkpoints  *Checkpoints
	ctx          context.Context
	cancel       context.CancelFunc
	closed       bool
	closeOnce    sync.Once
	closeDone    chan struct{}
	reapDone     chan struct{}
	streams      sync.WaitGroup
	next         uint64
}
type session struct {
	key, config, dir, system string
	dirOwned                 bool
	fps, awaiting            []string
	busy                     bool // protected by Sessions.mu, including startup and stream delivery
	discardUsage             bool // protected by Sessions.mu; set when Forget discards this session
	lastUsed                 time.Time
	order                    uint64
	driver                   Driver
	life                     context.Context
	cancel                   context.CancelFunc
	queue                    *eventQueue
	mu                       sync.Mutex // tool callbacks run concurrently with stream delivery
	pending                  map[string]chan ToolOutput
	orphanedUsage            Usage
	closed                   bool
	closeOnce                sync.Once
	closeErr                 error
	closeDone                chan struct{}
}

func NewSessions(kind Kind, options SessionOptions) (*Sessions, error) {
	if !providerKind.MatchString(kind.Name) || kind.Create == nil || options.DataDir == "" {
		return nil, errors.New("agent sessions require a provider kind, driver and data directory")
	}
	if options.Context == nil {
		options.Context = context.Background()
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if !options.DisableQuiet && options.Quiet <= 0 {
		options.Quiet = 25 * time.Millisecond
	}
	if options.Idle <= 0 {
		options.Idle = 20 * time.Minute
	}
	if options.Reap <= 0 {
		options.Reap = time.Minute
	}
	if options.MaxIdle <= 0 {
		options.MaxIdle = 16
	}
	if kind.Fingerprint == nil {
		kind.Fingerprint = Fingerprint
	}
	root := filepath.Join(options.DataDir, "sessions")
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(options.Context)
	manager := &Sessions{kind: kind, options: options, root: root, pool: map[string]*session{}, pendingUsage: map[string]Usage{}, ctx: ctx, cancel: cancel, closeDone: make(chan struct{}), reapDone: make(chan struct{})}
	if kind.Persistent {
		var err error
		manager.checkpoints, err = NewCheckpoints(options.DataDir, kind.Name, 256)
		if err != nil {
			cancel()
			return nil, err
		}
	}
	go manager.reapLoop()
	return manager, nil
}
func (m *Sessions) Count() int       { m.mu.Lock(); defer m.mu.Unlock(); return len(m.pool) }
func (s *session) pendingCount() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.pending) }
func endedOutput(text string) ToolOutput {
	return ToolOutput{Content: text, IsError: true, Images: []sdk.Image{}}
}
func (s *session) call(ctx context.Context, name string, args any) ToolOutput {
	return s.callWithID(ctx, name, args, "")
}
func (s *session) callWithID(ctx context.Context, name string, args any, remoteID string) ToolOutput {
	data, err := jsonutil.Encode(args)
	if err != nil {
		return endedOutput(err.Error())
	}
	if args == nil {
		data = []byte("{}")
	}
	id := "call_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20]
	result := make(chan ToolOutput, 1)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return endedOutput("The session has ended.")
	}
	if len(s.pending) >= 128 {
		s.mu.Unlock()
		s.queue.push(Event{Type: "failed", Detail: "agent pending tool calls exceeded their limit"})
		return endedOutput("Too many pending tool calls.")
	}
	s.pending[id] = result
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.pending, id); s.mu.Unlock() }()
	if !s.queue.push(Event{Type: "call", ID: id, RemoteID: remoteID, Name: name, Arguments: string(data)}) {
		return endedOutput("The session event queue is full.")
	}
	select {
	case output := <-result:
		return output
	case <-ctx.Done():
		return endedOutput("The tool call was cancelled.")
	}
}
func (s *session) resolve(id string, output ToolOutput) {
	s.mu.Lock()
	if result, ok := s.pending[id]; ok {
		delete(s.pending, id)
		result <- output
	}
	s.mu.Unlock()
}
func (s *session) close(root string, suspend bool) error {
	s.closeOnce.Do(func() {
		defer close(s.closeDone)
		s.mu.Lock()
		s.closed = true
		for id, result := range s.pending {
			result <- endedOutput("The session ended before the call ran.")
			delete(s.pending, id)
		}
		s.mu.Unlock()
		s.queue.close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if s.driver != nil {
			s.closeErr = s.driver.Close(ctx, !suspend)
		}
		if s.cancel != nil {
			s.cancel()
		}
		// Process shutdown and delayed Windows directory locks have separate bounds.
		cleanup, cleanupCancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cleanupCancel()
		if s.dirOwned {
			s.closeErr = errors.Join(s.closeErr, fsutil.RemoveTree(cleanup, root, s.dir))
		}
		s.fps, s.awaiting = nil, nil
	})
	return s.closeErr
}

// HasBilling keeps explicitly reported zero counts distinct from context-only
// updates. A zero output without an input is still an incomplete bill.
func (u Usage) HasBilling() bool {
	return u.hasInput() || u.hasOutput() ||
		(u.Cached != nil && *u.Cached > 0) ||
		(u.CacheWrite != nil && *u.CacheWrite > 0) ||
		(u.Reasoning != nil && *u.Reasoning > 0) ||
		(u.CostUSD != nil && *u.CostUSD > 0)
}

func addUsageCount(dst **int64, value *int64) {
	if value == nil {
		return
	}
	if *dst == nil {
		*dst = new(int64)
	}
	**dst += *value
}

func (u Usage) hasInput() bool  { return u.InputReported || u.Input != 0 }
func (u Usage) hasOutput() bool { return u.OutputReported || u.Output != 0 }

// AddSettlement joins independent bills. Check each before summing: a new
// session's input cannot fill a gap in the previous session's final bill.
// A context-only update, or an empty accumulator, is not a bill.
func (dst *Usage) AddSettlement(src Usage) {
	for _, bill := range []Usage{*dst, src} {
		if !bill.HasBilling() {
			continue
		}
		input, output := bill.hasInput(), bill.hasOutput()
		if !input || !output {
			dst.PartialUsage = true
		}
		if !input || bill.Input > 0 && bill.Cached == nil {
			dst.MissingCache = true
		}
	}
	dst.addDelta(src)
}

// Deltas from a single request can report input and output separately.
// Only positive input contributes to the cache denominator.
func (dst *Usage) addDelta(src Usage) {
	dst.InputReported = dst.hasInput() || src.hasInput()
	dst.OutputReported = dst.hasOutput() || src.hasOutput()
	dst.PartialUsage = dst.PartialUsage || src.PartialUsage
	dst.MissingCache = dst.MissingCache || src.MissingCache || src.Input > 0 && src.Cached == nil
	dst.Input += src.Input
	dst.Output += src.Output
	addUsageCount(&dst.Cached, src.Cached)
	addUsageCount(&dst.CacheWrite, src.CacheWrite)
	addUsageCount(&dst.Reasoning, src.Reasoning)
	if src.CostUSD != nil {
		if dst.CostUSD == nil {
			dst.CostUSD = new(float64)
		}
		*dst.CostUSD += *src.CostUSD
	}
}

func (s *session) recordOrphanedUsage(u Usage) {
	if !u.HasBilling() {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.orphanedUsage.addDelta(u)
	}
	s.mu.Unlock()
}

func (s *session) takeOrphanedUsage() *Usage {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.orphanedUsage.HasBilling() {
		return nil
	}
	u := s.orphanedUsage
	s.orphanedUsage = Usage{}
	return &u
}

func (m *Sessions) addPendingUsage(s *session, u Usage) {
	if s == nil || s.key == "" || !u.HasBilling() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || s.discardUsage {
		return
	}
	acc := m.pendingUsage[s.key]
	acc.AddSettlement(u)
	m.pendingUsage[s.key] = acc
}

func (m *Sessions) takePendingUsage(key string) *Usage {
	if key == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.pendingUsage[key]
	if !ok {
		return nil
	}
	delete(m.pendingUsage, key)
	return &u
}

func (m *Sessions) forget(s *session, suspend bool) {
	if s == nil {
		return
	}
	m.mu.Lock()
	current := m.pool[s.key]
	if s.key != "" && current == s {
		delete(m.pool, s.key)
	}
	if !suspend && s.key != "" && m.checkpoints != nil && (current == nil || current == s) {
		_ = m.checkpoints.Remove(s.key)
	}
	m.mu.Unlock()
	_ = s.close(m.root, suspend)
	if !suspend && s.key != "" {
		m.mu.Lock()
		skip := m.closed || s.discardUsage
		m.mu.Unlock()
		if !skip {
			if orphaned := s.takeOrphanedUsage(); orphaned != nil {
				m.addPendingUsage(s, *orphaned)
			}
			if drainer, ok := s.driver.(UsageDrainer); ok {
				if drained := drainer.DrainUsage(); drained != nil {
					m.addPendingUsage(s, *drained)
				}
			}
		}
	}
}

// Forget releases deleted or explicitly stopped conversations, including tools
// waiting between steps. Other conversations continue independently.
func (m *Sessions) Forget(ctx context.Context, key string) error {
	m.mu.Lock()
	delete(m.pendingUsage, key)
	s := m.pool[key]
	if s == nil {
		defer m.mu.Unlock()
		if m.checkpoints != nil {
			return m.checkpoints.Remove(key)
		}
		return nil
	}
	delete(m.pool, key)
	s.discardUsage = true
	busy := s.busy
	if busy {
		s.cancel()
		s.queue.close()
	}
	if m.checkpoints != nil {
		_ = m.checkpoints.Remove(key)
	}
	m.mu.Unlock()
	if !busy {
		_ = s.close(m.root, false)
	}
	select {
	case <-s.closeDone:
		return s.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func olderSession(s, other *session) bool {
	return other == nil || s.lastUsed.Before(other.lastUsed) || s.lastUsed.Equal(other.lastUsed) && s.order < other.order
}
func (m *Sessions) trimIdle() {
	m.mu.Lock()
	var evicted []*session
	for len(m.pool) > m.options.MaxIdle {
		var oldest *session
		for _, s := range m.pool {
			if !s.busy && s.pendingCount() == 0 && olderSession(s, oldest) {
				oldest = s
			}
		}
		if oldest == nil {
			break
		}
		delete(m.pool, oldest.key)
		evicted = append(evicted, oldest)
	}
	m.mu.Unlock()
	for _, s := range evicted {
		_ = s.close(m.root, true)
	}
}

func (m *Sessions) reap() {
	m.mu.Lock()
	var expired []*session
	for key, s := range m.pool {
		if !s.busy && m.options.Now().Sub(s.lastUsed) > m.options.Idle {
			delete(m.pool, key)
			expired = append(expired, s)
		}
	}
	m.mu.Unlock()
	for _, s := range expired {
		_ = s.close(m.root, true)
	}
}
func (m *Sessions) reapLoop() {
	defer close(m.reapDone)
	ticker := time.NewTicker(m.options.Reap)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			m.reap()
		}
	}
}
func (m *Sessions) Close(ctx context.Context) error {
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		clear(m.pendingUsage)
		m.cancel()
		m.mu.Unlock()
		go func() {
			defer close(m.closeDone)
			<-m.reapDone
			m.streams.Wait()
			m.mu.Lock()
			all := m.pool
			m.pool = map[string]*session{}
			m.mu.Unlock()
			for _, s := range all {
				m.forget(s, s.pendingCount() == 0)
			}
			if m.checkpoints != nil {
				_ = m.checkpoints.Close()
			}
		}()
	})
	select {
	case <-m.closeDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (m *Sessions) config(settings map[string]any, request sdk.Request) (string, error) {
	var effort any
	if !m.kind.MutableEffort && request.Effort != "" {
		effort = request.Effort
	}
	tools := request.Tools
	if tools == nil {
		tools = []sdk.Tool{}
	}
	if settings == nil {
		settings = map[string]any{}
	}
	data, err := jsonutil.Encode([]any{m.kind.Name, settings, request.Model, effort, tools})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])[:24], nil
}

// claim reserves only this conversation. Active sessions in other conversations
// never consume a semaphore; MaxIdle evicts idle processes, not coordinators.
func (m *Sessions) claim(key, config string) (*session, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx.Err() != nil {
		return nil, false, errors.New("agent provider is closed")
	}
	if s := m.pool[key]; key != "" && s != nil {
		if s.busy {
			return nil, false, errors.New("this conversation already has an active agent request")
		}
		s.busy = true
		return s, false, nil
	}
	s := &session{key: key, config: config, dir: filepath.Join(m.root, uuid.NewString()), busy: true, lastUsed: m.options.Now(), queue: newEventQueue(), pending: map[string]chan ToolOutput{}, closeDone: make(chan struct{})}
	s.life, s.cancel = context.WithCancel(m.ctx)
	m.next++
	s.order = m.next
	if key != "" {
		m.pool[key] = s
	}
	return s, true, nil
}
func (m *Sessions) open(ctx context.Context, s *session, settings map[string]any, request sdk.Request, system string, saved *Checkpoint) error {
	directory := s.dir
	if saved != nil && m.kind.ResumeDirectory {
		id, err := uuid.Parse(saved.Directory)
		if err != nil || id.String() != saved.Directory {
			return errors.New("invalid agent session checkpoint directory")
		}
		directory = filepath.Join(m.root, saved.Directory)
	}
	if err := os.Mkdir(directory, 0700); err != nil {
		return err
	}
	s.dir, s.dirOwned = directory, true
	driverContext := DriverContext{
		Settings:   settings,
		Model:      request.Model,
		Effort:     request.Effort,
		System:     system,
		Directory:  s.dir,
		Persistent: m.checkpoints != nil && s.key != "",
		Tools:      AgentTools{Specs: request.Tools, Call: s.call, CallWithID: s.callWithID},
		Now:        m.options.Now,
		Emit: func(event Event) {
			if !s.queue.push(event) && event.Type == "usage" && s.key != "" {
				s.recordOrphanedUsage(event.Usage)
			}
		},
	}
	if saved != nil {
		driverContext.Resume = saved.Driver
		s.fps = append([]string{}, saved.FPS...)
	}
	driver, err := m.kind.Create(driverContext)
	if err != nil {
		return err
	}
	if driver == nil {
		return errors.New("agent driver factory returned no driver")
	}
	s.driver, s.system = driver, system
	stop := context.AfterFunc(ctx, s.cancel)
	err = driver.Start(s.life)
	stop()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	var oldest *session
	if s.key != "" && len(m.pool) > m.options.MaxIdle {
		for _, other := range m.pool {
			if other != s && !other.busy && other.pendingCount() == 0 && olderSession(other, oldest) {
				oldest = other
			}
		}
		if oldest != nil {
			delete(m.pool, oldest.key)
		}
	}
	m.mu.Unlock()
	if oldest != nil {
		_ = oldest.close(m.root, true)
	}
	return nil
}
func deliveredMessages(ctx context.Context, request sdk.Request, remaining int) []sdk.Message {
	from := len(request.Messages) - remaining
	if request.Native != nil && request.Native.LoadImages != nil {
		return request.Native.LoadImages(ctx, from)
	}
	return request.Messages[from:]
}

func (m *Sessions) continuation(ctx context.Context, s *session, request sdk.Request, fps []string, system string) func(context.Context) error {
	if len(fps) <= len(s.fps) {
		return nil
	}
	for i, value := range s.fps {
		if fps[i] != value {
			return nil
		}
	}
	tail := deliveredMessages(ctx, request, len(fps)-len(s.fps))
	results := map[string]sdk.Message{}
	inputs := []sdk.Message{}
	count := 0
	for _, message := range tail {
		switch message.Role {
		case "assistant", "system":
			return nil
		case "tool":
			results[message.ToolCallID] = message
			count++
		case "user":
			inputs = append(inputs, message)
		}
	}
	var prefix *string
	if SystemHash(system) != SystemHash(s.system) {
		text := UpdatedInstructions(system)
		prefix = &text
	}
	if len(s.awaiting) == 0 {
		if count != 0 || len(inputs) == 0 {
			return nil
		}
		s.system = system
		return func(ctx context.Context) error {
			return s.driver.Prompt(ctx, JoinInput(inputs, prefix), request.Effort)
		}
	}
	if count != len(s.awaiting) {
		return nil
	}
	for _, id := range s.awaiting {
		if _, ok := results[id]; !ok {
			return nil
		}
	}
	s.system = system
	return func(ctx context.Context) error {
		extra := JoinInput(inputs, prefix)
		for index, id := range s.awaiting {
			result := results[id]
			images := append([]sdk.Image{}, result.Images...)
			content := result.Content
			if (len(inputs) > 0 || prefix != nil) && index == len(s.awaiting)-1 {
				content += "\n\n<arrived_meanwhile>\n" + extra.Text + "\n</arrived_meanwhile>"
				images = append(images, extra.Images...)
			}
			s.resolve(id, ToolOutput{Content: content, IsError: result.IsError, Images: images})
		}
		return nil
	}
}
func failure(err error, retryable, busy bool) sdk.Part {
	part := sdk.Part{Type: "finish", Reason: "error", Error: err.Error(), Retryable: retryable, Busy: busy}
	var native *NativeAgentError
	if errors.As(err, &native) {
		part.AgentError = native.Detail
	}
	return part
}

func (m *Sessions) Stream(ctx context.Context, settings map[string]any, request sdk.Request) iter.Seq[sdk.Part] {
	return func(yield func(sdk.Part) bool) {
		m.mu.Lock()
		if m.closed || m.ctx.Err() != nil {
			m.mu.Unlock()
			yield(failure(errors.New("agent provider is closed"), false, false))
			return
		}
		m.streams.Add(1)
		m.mu.Unlock()
		defer m.streams.Done()
		ctx, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(m.ctx, cancel)
		defer cancel()
		defer stop()
		if ctx.Err() != nil {
			return
		}
		if len(request.Messages) > 100000 {
			yield(failure(errors.New("agent history exceeded its message limit"), false, false))
			return
		}
		system := ""
		rest := request.Messages
		if len(rest) > 0 && rest[0].Role == "system" {
			system = rest[0].Content
			rest = rest[1:]
		}
		if len(request.Tools) > 0 {
			if system != "" {
				system += "\n\n"
			}
			system += PlaceNote
		}
		fps := make([]string, len(rest))
		native := request.Native
		if native != nil && len(native.ImageKeys) > 0 && len(native.ImageKeys) != len(request.Messages) {
			yield(failure(errors.New("invalid native history image keys"), false, false))
			return
		}
		for i, message := range rest {
			fps[i] = m.kind.Fingerprint(message)
			if native != nil && len(native.ImageKeys) > 0 {
				if keys := native.ImageKeys[len(request.Messages)-len(rest)+i]; len(keys) > 0 {
					encoded, _ := jsonutil.Encode(keys)
					fps[i] += ":" + hash(string(encoded))
				}
			}
		}
		config, err := m.config(settings, request)
		if err != nil {
			yield(failure(err, false, false))
			return
		}
		s, fresh, err := m.claim(request.Conversation, config)
		if err != nil {
			yield(failure(err, false, false))
			return
		}
		retained := false
		defer func() {
			if !retained || ctx.Err() != nil || s != nil && s.life.Err() != nil {
				m.forget(s, false)
			}
			if s != nil {
				m.mu.Lock()
				s.busy = false
				s.lastUsed = m.options.Now()
				m.next++
				s.order = m.next
				m.mu.Unlock()
			}
			m.trimIdle()
		}()
		var deliver func(context.Context) error
		if !fresh {
			if s.config == config {
				deliver = m.continuation(ctx, s, request, fps, system)
			}
			if deliver == nil {
				m.forget(s, false)
				s, fresh, err = m.claim(request.Conversation, config)
				if err != nil {
					yield(failure(err, false, false))
					return
				}
			}
		}
		if fresh {
			var saved *Checkpoint
			if m.checkpoints != nil && s.key != "" {
				saved = m.checkpoints.Read(s.key)
			}
			compatible := saved != nil && saved.Config == config && len(fps) > len(saved.FPS)
			if compatible {
				for i, value := range saved.FPS {
					if fps[i] != value {
						compatible = false
						break
					}
				}
				for _, message := range rest[len(saved.FPS):] {
					if message.Role != "user" {
						compatible = false
					}
				}
			}
			initial := system
			if compatible {
				initial = saved.System
			} else {
				saved = nil
			}
			if saved == nil && native != nil && native.RequireResume {
				yield(sdk.Part{Type: "replay-required"})
				return
			}
			err = m.open(ctx, s, settings, request, initial, saved)
			if err != nil && saved != nil {
				if native != nil && native.RequireResume {
					yield(sdk.Part{Type: "replay-required"})
					return
				}
				m.forget(s, false)
				s, _, err = m.claim(request.Conversation, config)
				if err == nil {
					err = m.open(ctx, s, settings, request, system, nil)
				}
			}
			if err != nil {
				if ctx.Err() == nil {
					retryable := false
					var native *NativeAgentError
					if errors.As(err, &native) {
						retryable = native.Retryable
					}
					yield(failure(err, retryable, false))
				}
				return
			}
			if compatible && len(s.fps) > 0 {
				deliver = m.continuation(ctx, s, request, fps, system)
			}
			if deliver == nil {
				if native != nil && native.RequireResume {
					yield(sdk.Part{Type: "replay-required"})
					return
				}
				rest = deliveredMessages(ctx, request, len(rest))
				var input Input
				if seeder, ok := s.driver.(HistorySeeder); ok {
					input, err = seeder.Seed(ctx, rest)
				} else if request.Conversation == "" && len(request.Tools) == 0 {
					budget := DefaultStatelessReplayBytes
					if budgeter, ok := s.driver.(StatelessHistoryBudgeter); ok {
						budget = budgeter.StatelessHistoryBudget(system)
					}
					input = RenderHistoryWithBudget(rest, budget)
				} else if budgeter, ok := s.driver.(HistoryBudgeter); ok {
					input = RenderHistoryWithBudget(rest, budgeter.HistoryBudget(system))
				} else {
					input = RenderHistory(rest)
				}
				if err != nil {
					yield(failure(err, false, false))
					return
				}
				deliver = func(ctx context.Context) error { return s.driver.Prompt(ctx, input, request.Effort) }
			}
		}
		if s.key != "" && m.checkpoints != nil {
			_ = m.checkpoints.Remove(s.key)
		}
		s.fps = append([]string{}, fps...)
		if configurable, ok := s.driver.(EffortConfigurer); ok {
			err = configurable.Configure(ctx, request.Effort)
		}
		stepStartedAt := m.options.Now().UnixMilli()
		if err == nil {
			if !fresh {
				if preparer, ok := s.driver.(StepPreparer); ok {
					preparer.PrepareStep()
				}
				s.queue.markPreDeliveryEvents()
			}
			stepStartedAt = m.options.Now().UnixMilli()
			if !yield(sdk.Part{Type: "request-start", StartedAt: stepStartedAt}) {
				return
			}
			err = deliver(ctx)
		}
		if err != nil {
			if ctx.Err() == nil && s.life.Err() == nil {
				yield(failure(err, true, false))
			}
			return
		}
		retained = m.consume(ctx, s, request, stepStartedAt, yield)
	}
}

func (m *Sessions) consume(ctx context.Context, s *session, request sdk.Request, stepStartedAt int64, yield func(sdk.Part) bool) bool {
	var batch responseBatch
	var text strings.Builder
	var usage Usage
	counted := false
	var stepOutput int64
	hasStepOutputOverride := false
	var lastOutputAt int64
	usagePart := func() bool {
		if pending := m.takePendingUsage(s.key); pending != nil {
			if usage.ContextInput == nil {
				// Pending usage is billing settled from a previously closed
				// session, not the current step's context size. Preserve any
				// step-local direct Input as ContextInput, or mark ContextInput
				// explicitly as 0 so callers do not mistake merged prior totals
				// for the active context window.
				if counted && usage.Input > 0 {
					cur := usage.Input
					usage.ContextInput = &cur
				} else {
					usage.ContextInput = new(int64(0))
				}
			}
			// Pending usage is billing settled from a previously closed session,
			// not tokens generated during this step. Keep StepOutput scoped to
			// this step's own output so TPS does not count prior-session totals.
			hasStepOutputOverride = true
			counted = true
			usage.AddSettlement(*pending)
		}
		if !counted {
			return true
		}
		if hasStepOutputOverride {
			usage.StepOutput = new(stepOutput)
		}
		if usage.Reasoning != nil && *usage.Reasoning == 0 {
			usage.Reasoning = nil
		}
		part := sdk.Part{
			Type: "usage", ContextInput: usage.ContextInput, StepOutput: usage.StepOutput,
			Cached: usage.Cached, CacheWrite: usage.CacheWrite, MissingCache: usage.MissingCache,
			Reasoning: usage.Reasoning, CostUSD: usage.CostUSD, PartialUsage: usage.PartialUsage,
		}
		if usage.InputReported {
			part.Input = &usage.Input
		}
		if usage.OutputReported {
			part.Output = &usage.Output
		}
		return yield(part)
	}
	for {
		var (
			event   Event
			timeout bool
			err     error
		)
		if len(batch.received) > 0 && batch.ready() {
			timeout = true
		} else if len(batch.received) > 0 && m.options.DisableQuiet {
			event, timeout, err = s.queue.tryNext(ctx)
		} else {
			wait := time.Duration(0)
			if len(batch.received) > 0 {
				wait = batch.wait(m.options.Quiet)
			}
			event, timeout, err = s.queue.next(ctx, wait)
		}
		if err != nil {
			if ctx.Err() == nil && s.life.Err() == nil {
				yield(failure(err, true, false))
			}
			return false
		}
		if timeout {
			batch.order()
			calls := make([]sdk.ToolCall, len(batch.received))
			for i, call := range batch.received {
				calls[i] = sdk.ToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments}
				if !yield(sdk.Part{Type: "tool-call", ID: call.ID, Name: call.Name, Arguments: call.Arguments, StartedAt: call.StartedAt}) {
					return false
				}
			}
			if !usagePart() {
				return false
			}
			s.awaiting = make([]string, len(calls))
			for i, call := range calls {
				s.awaiting[i] = call.ID
			}
			s.fps = append(s.fps, m.kind.Fingerprint(sdk.Message{Role: "assistant", Content: text.String(), ToolCalls: calls}))
			return yield(sdk.Part{Type: "finish", Reason: "tool-calls", FinishedAt: lastOutputAt}) && s.key != ""
		}
		switch event.Type {
		case "context-compacted":
			if !yield(sdk.Part{Type: "context-compacted"}) {
				return false
			}
		case "request-start":
			ts := event.StartedAt
			if ts == 0 {
				ts = m.options.Now().UnixMilli()
			}
			if !yield(sdk.Part{Type: "request-start", StartedAt: ts}) {
				return false
			}
		case "output-start":
			ts := event.StartedAt
			if ts == 0 {
				ts = m.options.Now().UnixMilli()
			}
			lastOutputAt = m.options.Now().UnixMilli()
			if !yield(sdk.Part{Type: "output-start", StartedAt: ts, Reason: event.StopReason}) {
				return false
			}
		case "call-announced", "call-started":
			if event.Type == "call-started" && batch.raw {
				break
			}
			batch.raw = batch.raw || event.Type == "call-announced"
			if err := batch.announce(event.RemoteID); err != nil {
				yield(failure(err, false, false))
				return false
			}
		case "response-complete":
			if len(batch.expected) > 0 {
				batch.complete = true
			}
		case "call":
			if event.RemoteID != "" {
				for _, previous := range batch.received {
					if previous.RemoteID == event.RemoteID {
						yield(failure(errors.New("duplicate native tool RPC"), false, false))
						return false
					}
				}
			}
			if len(batch.received) >= 128 {
				yield(failure(errors.New("agent tool calls exceeded their limit"), false, false))
				return false
			}
			batch.received = append(batch.received, event)
			lastOutputAt = m.options.Now().UnixMilli()
			if !yield(sdk.Part{Type: "alive"}) {
				return false
			}
		case "text":
			if len(event.Text) > 64<<20-text.Len() {
				yield(failure(errors.New("agent response exceeded its size limit"), false, false))
				return false
			}
			text.WriteString(event.Text)
			if event.Text != "" {
				lastOutputAt = m.options.Now().UnixMilli()
				if !yield(sdk.Part{Type: "text", Text: event.Text, StartedAt: event.StartedAt}) {
					return false
				}
			}
		case "reasoning":
			if event.Text != "" {
				if event.PreDelivery {
					ts := event.StartedAt
					if ts <= 0 || ts >= stepStartedAt {
						ts = max(int64(1), stepStartedAt-1)
					}
					if !yield(sdk.Part{Type: "reasoning", Text: event.Text, StartedAt: ts}) {
						return false
					}
					break
				}
				ts := event.StartedAt
				if ts == 0 {
					ts = m.options.Now().UnixMilli()
				}
				if ts >= stepStartedAt {
					lastOutputAt = m.options.Now().UnixMilli()
				}
				if !yield(sdk.Part{Type: "reasoning", Text: event.Text, StartedAt: ts}) {
					return false
				}
			}
		case "alive":
			if !yield(sdk.Part{Type: "alive"}) {
				return false
			}
		case "usage":
			counted = true
			u := event.Usage
			usage.addDelta(u)
			if u.StepOutput != nil {
				stepOutput += *u.StepOutput
				hasStepOutputOverride = true
			} else {
				stepOutput += u.Output
			}
			if u.ContextInput != nil {
				value := *u.ContextInput
				usage.ContextInput = &value
			}
		case "failed":
			part := failure(errors.New(event.Detail), event.Retryable, event.Busy)
			part.AgentError = event.AgentError
			yield(part)
			return false
		case "done":
			doneAt := m.options.Now().UnixMilli()
			for _, call := range batch.received {
				s.resolve(call.ID, endedOutput("The turn ended before the call ran."))
			}
			if !usagePart() {
				return false
			}
			s.awaiting = nil
			s.fps = append(s.fps, m.kind.Fingerprint(sdk.Message{Role: "assistant", Content: text.String()}))
			if cp, ok := s.driver.(Checkpointer); ok && m.checkpoints != nil && s.key != "" {
				if data, err := cp.Checkpoint(); err == nil && driverPresent(data) {
					m.mu.Lock()
					if m.pool[s.key] == s && s.life.Err() == nil {
						saved := Checkpoint{Config: s.config, System: s.system, FPS: s.fps, Driver: data}
						if m.kind.ResumeDirectory {
							saved.Directory = filepath.Base(s.dir)
						}
						_ = m.checkpoints.Write(s.key, saved)
					}
					m.mu.Unlock()
				}
			}
			reason := event.StopReason
			if reason == "" {
				reason = "stop"
			}
			return yield(sdk.Part{Type: "finish", Reason: reason, FinishedAt: doneAt}) && s.key != ""
		default:
			yield(failure(fmt.Errorf("unknown agent event %q", event.Type), false, false))
			return false
		}
	}
}
