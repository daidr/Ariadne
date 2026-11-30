package statusbar

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/modelstep"
	"github.com/daidr/Ariadne/internal/projectsettings"
	"github.com/daidr/Ariadne/internal/realtime"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/sdk"
)

const (
	eventBatchLimit         = 100
	maxTrackedConversations = 256
	defaultThrottleInterval = 250 * time.Millisecond
	streamTPSWindowMs       = 2000
	streamTPSMinElapsedMs   = 250
	streamThrottleInterval  = 300 * time.Millisecond
	waitFirstTokenTick      = time.Second
	localPluginTimeout      = 1500 * time.Millisecond
	networkPluginTimeout    = 8 * time.Second
	forceNetworkCooldown    = 3 * time.Second
	maxFailureBackoff       = 15 * time.Minute
	maxStaleCacheMultiplier = 5
)

type Options struct {
	Repository *core.Repository
	Settings   *settings.Store
	Registry   *Registry
	State      *realtime.State
	Now        func() time.Time
	OnError    func(error)
}

type tokenSample struct {
	at    int64
	delta float64
}

type conversationMetrics struct {
	hydrated             bool
	streaming            bool
	stepStartedAt        int64
	stepFirstOutputAt    *int64
	samples              []tokenSample
	totalEstTokens       float64
	lastTTFTMs           *int64
	lastTPS              *float64
	liveTPS              *float64
	lastStepDurationMs   *int64
	lastStepOutputTokens int64
	turnStartedAt        int64
	turnSteps            int
	turnOutputTokens     int64
	turnOutputDurationMs int64
}

type trackedConversation struct {
	projectID string
	lastSeen  int64
}

type pluginCacheEntry struct {
	gen         uint64
	projectID   string
	items       []ItemView
	fetchedAt   time.Time
	inFlight    bool
	invalidated bool
	waiters     []chan struct{}
	lastError   string
	failures    int
	nextRetryAt time.Time
	hasValue    bool
}

type pendingRender struct {
	projectID string
	events    map[string]bool
	timer     *time.Timer
}

// Service coordinates built-in and plugin status bar rendering, caching, throttling,
// and transient snapshot publishing over realtime.State.
type Service struct {
	options  Options
	registry *Registry
	now      func() time.Time

	mu          sync.Mutex
	life        context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	cursor      int64
	wg          sync.WaitGroup
	tracked     map[string]trackedConversation
	metrics     map[string]*conversationMetrics
	pending     map[string]*pendingRender
	waitTimers  map[string]*time.Timer
	cacheGen    uint64
	pluginCache map[string]*pluginCacheEntry
	providerErr map[string]string
}

func NewService(options Options) (*Service, error) {
	if options.Repository == nil || options.Settings == nil {
		return nil, errors.New("status bar service requires repository and settings")
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	registry := options.Registry
	if registry == nil {
		registry = NewRegistry()
	}
	svc := &Service{
		options:     options,
		registry:    registry,
		now:         now,
		tracked:     map[string]trackedConversation{},
		metrics:     map[string]*conversationMetrics{},
		pending:     map[string]*pendingRender{},
		waitTimers:  map[string]*time.Timer{},
		pluginCache: map[string]*pluginCacheEntry{},
		providerErr: map[string]string{},
	}
	registry.OnChange(svc.InvalidateAll)
	return svc, nil
}

func (service *Service) Registry() *Registry { return service.registry }

func (service *Service) LastError(kind string) string {
	service.mu.Lock()
	defer service.mu.Unlock()
	return service.providerErr[kind]
}

func (service *Service) reportError(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	if service.options.OnError != nil {
		func() { defer func() { recover() }(); service.options.OnError(err) }()
	}
}

func (service *Service) Start(ctx context.Context) error {
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.cancel != nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var tail int64
	if err := service.options.Repository.Store.DB().QueryRowContext(ctx, `SELECT coalesce(max(seq), 0) FROM events`).Scan(&tail); err != nil {
		return err
	}
	service.cursor = tail
	watch, unwatch := service.options.Repository.Store.Watch()
	life, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	service.life = life
	service.cancel = cancel
	service.done = done
	go func() {
		defer close(done)
		defer unwatch()
		for {
			if err := service.drain(life); err != nil {
				service.reportError(err)
			}
			select {
			case <-life.Done():
				return
			case _, ok := <-watch:
				if !ok {
					return
				}
			}
		}
	}()
	return nil
}

func (service *Service) Stop(ctx context.Context) error {
	service.mu.Lock()
	cancel, done := service.cancel, service.done
	if cancel != nil {
		cancel()
	}
	for id, p := range service.pending {
		if p.timer != nil {
			p.timer.Stop()
		}
		delete(service.pending, id)
	}
	for id, timer := range service.waitTimers {
		if timer != nil {
			timer.Stop()
		}
		delete(service.waitTimers, id)
	}
	service.mu.Unlock()

	if done != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
		}
	}
	wgDone := make(chan struct{})
	go func() {
		service.wg.Wait()
		close(wgDone)
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-wgDone:
	}
	service.mu.Lock()
	if service.done == done {
		service.life = nil
		service.cancel = nil
		service.done = nil
	}
	service.mu.Unlock()
	return nil
}

func (service *Service) backgroundContext() context.Context {
	service.mu.Lock()
	life := service.life
	service.mu.Unlock()
	if life != nil {
		return life
	}
	return context.Background()
}

func (service *Service) drain(ctx context.Context) error {
	db := service.options.Repository.Store.DB()
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		service.mu.Lock()
		since := service.cursor
		service.mu.Unlock()

		rows, err := db.QueryContext(ctx, `SELECT seq, id, type, project_id, data, at
			FROM events WHERE seq > ? ORDER BY seq ASC LIMIT ?`, since, eventBatchLimit)
		if err != nil {
			return err
		}
		batch := make([]eventstore.Event, 0, eventBatchLimit)
		for rows.Next() {
			var ev eventstore.Event
			var data string
			if err := rows.Scan(&ev.Seq, &ev.ID, &ev.Type, &ev.ProjectID, &data, &ev.At); err != nil {
				rows.Close()
				return err
			}
			ev.Data = json.RawMessage(data)
			batch = append(batch, ev)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(batch) == 0 {
			return nil
		}
		for _, ev := range batch {
			service.mu.Lock()
			if ev.Seq > service.cursor {
				service.cursor = ev.Seq
			}
			service.mu.Unlock()
			service.handleEvent(ev)
		}
		if len(batch) < eventBatchLimit {
			return nil
		}
	}
}

func (service *Service) handleEvent(ev eventstore.Event) {
	var data map[string]any
	if len(ev.Data) > 0 {
		_ = json.Unmarshal(ev.Data, &data)
	}
	convID, _ := data["conversationId"].(string)
	if convID == "" {
		convID, _ = data["threadId"].(string)
	}

	var logicalEvent string
	notifyCoordinator := false

	switch ev.Type {
	case "turn.started":
		logicalEvent = "turn.started"
		notifyCoordinator = true
		if convID != "" {
			service.mu.Lock()
			m := service.ensureMetricsLocked(convID)
			m.turnStartedAt = ev.At
			m.turnSteps = 0
			m.turnOutputTokens = 0
			m.turnOutputDurationMs = 0
			m.hydrated = true
			service.mu.Unlock()
		}
	case "turn.step":
		logicalEvent = "step.finished"
		if convID != "" {
			service.applyStepEventMetrics(convID, data, ev.At)
		}
	case "turn.finished":
		logicalEvent = "turn.finished"
		notifyCoordinator = true
		if convID != "" {
			service.mu.Lock()
			if m := service.metrics[convID]; m != nil {
				m.streaming = false
				m.liveTPS = nil
				m.samples = nil
			}
			service.stopWaitTimerLocked(convID)
			service.mu.Unlock()
		}
	case "conversation.compacted":
		logicalEvent = "step.finished"
	case "workspace.opened", "workspace.removed":
		logicalEvent = "workspace.changed"
	case "branch.changes_synced", "turn.changed", "branch.merged", "branch.merge_undone":
		logicalEvent = "changes.updated"
	case "pull_request.synced":
		logicalEvent = "pr.updated"
	case "thread.model_set", "thread.reported", "thread.stopped", "thread.created":
		logicalEvent = "turn.finished"
		notifyCoordinator = true
	default:
		return
	}

	if convID != "" {
		service.trackLockedSafe(ev.ProjectID, convID)
		service.scheduleRender(ev.ProjectID, convID, logicalEvent, defaultThrottleInterval)
	}
	if notifyCoordinator && ev.ProjectID != "" {
		// Coordinator conversations may display builtin.active_threads or project-scoped plugins.
		service.scheduleProjectCoordinators(ev.ProjectID, logicalEvent)
	}
}

func (service *Service) scheduleProjectCoordinators(projectID, event string) {
	service.mu.Lock()
	ids := make([]string, 0, 2)
	for convID, entry := range service.tracked {
		if entry.projectID == projectID && strings.HasPrefix(convID, "crd_") {
			ids = append(ids, convID)
		}
	}
	service.mu.Unlock()
	for _, id := range ids {
		service.scheduleRender(projectID, id, event, defaultThrottleInterval)
	}
}

func (service *Service) ensureMetricsLocked(conversationID string) *conversationMetrics {
	m := service.metrics[conversationID]
	if m == nil {
		m = &conversationMetrics{}
		service.metrics[conversationID] = m
	}
	return m
}

func (service *Service) stopWaitTimerLocked(conversationID string) {
	if timer, ok := service.waitTimers[conversationID]; ok {
		if timer != nil {
			timer.Stop()
		}
		delete(service.waitTimers, conversationID)
	}
}

func (service *Service) applyStepEventMetrics(conversationID string, data map[string]any, finishedAt int64) {
	timing, _ := data["timing"].(map[string]any)
	startedAt, _ := asInt64(timing["startedAt"])
	firstOutputAt, hasFirst := asInt64(timing["firstOutputAt"])
	usage, _ := data["usage"].(map[string]any)
	outputTokens, _ := asInt64(usage["output"])

	service.mu.Lock()
	defer service.mu.Unlock()
	m := service.ensureMetricsLocked(conversationID)
	m.hydrated = true
	if startedAt > 0 && hasFirst && firstOutputAt >= startedAt {
		ttft := firstOutputAt - startedAt
		m.lastTTFTMs = &ttft
	}
	if startedAt > 0 && finishedAt >= startedAt {
		dur := finishedAt - startedAt
		m.lastStepDurationMs = &dur
	}
	if outputTokens > 0 {
		m.lastStepOutputTokens = outputTokens
		genStart := startedAt
		if hasFirst && firstOutputAt > 0 {
			genStart = firstOutputAt
		}
		if genStart > 0 && finishedAt > genStart {
			genMs := max(int64(50), finishedAt-genStart)
			tps := float64(outputTokens) * 1000.0 / float64(genMs)
			m.lastTPS = &tps
		}
	}
}

// ReportStepProgress ingests real-time modelstep streaming progress to drive live TTFT and TPS.
func (service *Service) ReportStepProgress(projectID, conversationID string, progress modelstep.Progress) {
	if conversationID == "" {
		return
	}
	nowMs := progress.Now
	if nowMs <= 0 {
		nowMs = service.now().UnixMilli()
	}

	immediate := false
	event := "stream"

	service.mu.Lock()
	service.trackLocked(projectID, conversationID)
	m := service.ensureMetricsLocked(conversationID)
	m.hydrated = true

	switch {
	case progress.Aborted:
		m.streaming = false
		m.liveTPS = nil
		m.samples = nil
		service.stopWaitTimerLocked(conversationID)
		immediate = true
		event = "step.finished"

	case progress.Done:
		m.streaming = false
		m.liveTPS = nil
		m.samples = nil
		service.stopWaitTimerLocked(conversationID)
		if progress.StartedAt > 0 && progress.FirstOutputAt != nil && *progress.FirstOutputAt >= progress.StartedAt {
			ttft := *progress.FirstOutputAt - progress.StartedAt
			m.lastTTFTMs = &ttft
		}
		if progress.StartedAt > 0 && nowMs >= progress.StartedAt {
			dur := nowMs - progress.StartedAt
			m.lastStepDurationMs = &dur
		}
		var outTokens int64
		if progress.Usage != nil && progress.Usage.Output > 0 {
			outTokens = progress.Usage.Output
		} else if progress.TotalEstTokens >= 1 {
			outTokens = int64(math.Round(progress.TotalEstTokens))
		}
		if outTokens > 0 {
			m.lastStepOutputTokens = outTokens
			genStart := progress.StartedAt
			if progress.FirstOutputAt != nil && *progress.FirstOutputAt > 0 {
				genStart = *progress.FirstOutputAt
			}
			if genStart > 0 {
				genMs := max(int64(50), nowMs-genStart)
				tps := float64(outTokens) * 1000.0 / float64(genMs)
				m.lastTPS = &tps
				m.turnSteps++
				m.turnOutputTokens += outTokens
				m.turnOutputDurationMs += genMs
			}
		}
		immediate = true
		event = "step.finished"

	default:
		isNewStep := !m.streaming || (progress.StartedAt > 0 && progress.StartedAt != m.stepStartedAt)
		if isNewStep {
			m.streaming = true
			m.stepStartedAt = progress.StartedAt
			if m.stepStartedAt <= 0 {
				m.stepStartedAt = nowMs
			}
			m.stepFirstOutputAt = nil
			m.samples = nil
			m.totalEstTokens = 0
			m.liveTPS = nil
			immediate = true
		}
		if progress.FirstOutputAt != nil && m.stepFirstOutputAt == nil {
			v := *progress.FirstOutputAt
			m.stepFirstOutputAt = &v
			if m.stepStartedAt > 0 && v >= m.stepStartedAt {
				ttft := v - m.stepStartedAt
				m.lastTTFTMs = &ttft
			}
			service.stopWaitTimerLocked(conversationID)
			immediate = true
		}
		if progress.DeltaTokens > 0 {
			m.totalEstTokens = progress.TotalEstTokens
			m.samples = append(m.samples, tokenSample{at: nowMs, delta: progress.DeltaTokens})
			cutoff := nowMs - streamTPSWindowMs
			trim := 0
			for trim < len(m.samples) && m.samples[trim].at < cutoff {
				trim++
			}
			if trim > 0 {
				m.samples = slices.Clone(m.samples[trim:])
			}
			if m.stepFirstOutputAt != nil && nowMs-*m.stepFirstOutputAt >= streamTPSMinElapsedMs && m.totalEstTokens >= 2 {
				winStart := max(*m.stepFirstOutputAt, cutoff)
				winMs := nowMs - winStart
				if winMs >= streamTPSMinElapsedMs {
					var sum float64
					for _, s := range m.samples {
						sum += s.delta
					}
					if sum > 0 {
						tps := sum * 1000.0 / float64(winMs)
						m.liveTPS = &tps
					}
				}
			}
		}
		if m.streaming && m.stepFirstOutputAt == nil {
			service.armWaitTimerLocked(projectID, conversationID)
		}
	}
	service.mu.Unlock()

	delay := streamThrottleInterval
	if immediate {
		delay = 0
	}
	service.scheduleRender(projectID, conversationID, event, delay)
}

func (service *Service) armWaitTimerLocked(projectID, conversationID string) {
	if _, exists := service.waitTimers[conversationID]; exists {
		return
	}
	service.waitTimers[conversationID] = time.AfterFunc(waitFirstTokenTick, func() {
		service.mu.Lock()
		delete(service.waitTimers, conversationID)
		m := service.metrics[conversationID]
		stillWaiting := m != nil && m.streaming && m.stepFirstOutputAt == nil
		if stillWaiting {
			service.armWaitTimerLocked(projectID, conversationID)
		}
		service.mu.Unlock()
		if stillWaiting {
			service.scheduleRender(projectID, conversationID, "stream", 0)
		}
	})
}

func (service *Service) trackLockedSafe(projectID, conversationID string) {
	service.mu.Lock()
	service.trackLocked(projectID, conversationID)
	service.mu.Unlock()
}

func (service *Service) trackLocked(projectID, conversationID string) {
	if conversationID == "" {
		return
	}
	nowMs := service.now().UnixMilli()
	entry := service.tracked[conversationID]
	if projectID != "" {
		entry.projectID = projectID
	}
	entry.lastSeen = nowMs
	service.tracked[conversationID] = entry
	if len(service.tracked) > maxTrackedConversations {
		oldestID := ""
		var oldestSeen int64 = math.MaxInt64
		for id, item := range service.tracked {
			if id == conversationID {
				continue
			}
			if item.lastSeen < oldestSeen {
				oldestSeen = item.lastSeen
				oldestID = id
			}
		}
		if oldestID != "" {
			delete(service.tracked, oldestID)
			delete(service.metrics, oldestID)
		}
	}
}

// TrackConversation records a conversation as actively viewed and triggers an immediate
// snapshot publication (without blocking on slow network plugins).
func (service *Service) TrackConversation(ctx context.Context, conversationID string) {
	if conversationID == "" {
		return
	}
	conv, err := service.options.Repository.GetConversation(ctx, conversationID)
	if err != nil {
		return
	}
	service.trackLockedSafe(conv.ProjectID, conv.ID)
	service.wg.Add(1)
	go func() {
		defer service.wg.Done()
		bg := service.backgroundContext()
		if _, err := service.renderAndPublish(bg, conv.ID, map[string]bool{"init": true}, "", false); err != nil {
			service.reportError(err)
		}
	}()
}

// Refresh recomputes and publishes the status bar for one conversation.
// When force is true, plugin caches are bypassed (subject to a short cooldown for network plugins).
func (service *Service) Refresh(ctx context.Context, conversationID, providerKind string, force bool) (*Update, error) {
	if strings.TrimSpace(conversationID) == "" {
		return nil, domainerr.New("error.invalidBody", map[string]any{"reason": "conversationId"})
	}
	conv, err := service.options.Repository.GetConversation(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	service.trackLockedSafe(conv.ProjectID, conv.ID)
	events := map[string]bool{"manual": true}
	return service.renderAndPublish(ctx, conv.ID, events, strings.TrimSpace(providerKind), force)
}

// CheckProvider tests a plugin status bar provider using saved settings merged with an optional draft.
func (service *Service) CheckProvider(ctx context.Context, kind string, draft settings.Object) (sdk.StatusBarCheckResult, error) {
	provider, ok := service.registry.Get(kind)
	if !ok {
		return sdk.StatusBarCheckResult{}, domainerr.NotFound(kind)
	}
	values, err := service.options.Settings.StatusBarDraftValues(kind, provider.Info(), draft, service.registry.Validate)
	if err != nil {
		return sdk.StatusBarCheckResult{}, err
	}
	checkCtx, cancel := context.WithTimeout(ctx, networkPluginTimeout)
	defer cancel()
	return service.registry.Check(checkCtx, kind, values)
}

func closeWaiters(waiters []chan struct{}) {
	for _, ch := range waiters {
		close(ch)
	}
}

func (service *Service) evictProjectCacheLocked(projectID string) []chan struct{} {
	var waiters []chan struct{}
	for key, entry := range service.pluginCache {
		if entry.projectID != projectID {
			continue
		}
		entry.invalidated = true
		entry.inFlight = false
		if len(entry.waiters) > 0 {
			waiters = append(waiters, entry.waiters...)
			entry.waiters = nil
		}
		delete(service.pluginCache, key)
	}
	return waiters
}

// InvalidateAll clears plugin caches and refreshes all tracked conversations.
func (service *Service) InvalidateAll() {
	service.mu.Lock()
	service.cacheGen++
	var waiters []chan struct{}
	for _, entry := range service.pluginCache {
		entry.invalidated = true
		entry.inFlight = false
		if len(entry.waiters) > 0 {
			waiters = append(waiters, entry.waiters...)
			entry.waiters = nil
		}
	}
	service.pluginCache = map[string]*pluginCacheEntry{}
	service.providerErr = map[string]string{}
	tracked := make([]struct{ projectID, convID string }, 0, len(service.tracked))
	for convID, entry := range service.tracked {
		tracked = append(tracked, struct{ projectID, convID string }{entry.projectID, convID})
	}
	service.mu.Unlock()

	closeWaiters(waiters)
	for _, item := range tracked {
		service.scheduleRender(item.projectID, item.convID, "settings.changed", 0)
	}
}

// InvalidateProject clears project- and conversation-scoped plugin caches for one
// project and refreshes its tracked conversations.
func (service *Service) InvalidateProject(projectID string) {
	if projectID == "" {
		return
	}
	service.mu.Lock()
	waiters := service.evictProjectCacheLocked(projectID)
	tracked := make([]string, 0, 4)
	for convID, entry := range service.tracked {
		if entry.projectID == projectID {
			tracked = append(tracked, convID)
		}
	}
	service.mu.Unlock()

	closeWaiters(waiters)
	for _, convID := range tracked {
		service.scheduleRender(projectID, convID, "project.updated", 0)
	}
}

// DropProject removes all tracked conversations, metrics, timers, and project caches for a deleted project.
func (service *Service) DropProject(projectID string) {
	if projectID == "" {
		return
	}
	service.mu.Lock()
	for convID, entry := range service.tracked {
		if entry.projectID == projectID {
			delete(service.tracked, convID)
			delete(service.metrics, convID)
			service.stopWaitTimerLocked(convID)
			if p, ok := service.pending[convID]; ok {
				if p.timer != nil {
					p.timer.Stop()
				}
				delete(service.pending, convID)
			}
		}
	}
	waiters := service.evictProjectCacheLocked(projectID)
	service.mu.Unlock()
	closeWaiters(waiters)
}

func (service *Service) scheduleRender(projectID, conversationID, event string, delay time.Duration) {
	if conversationID == "" {
		return
	}
	service.mu.Lock()
	if service.life != nil && service.life.Err() != nil {
		service.mu.Unlock()
		return
	}
	entry := service.pending[conversationID]
	if entry == nil {
		entry = &pendingRender{
			projectID: projectID,
			events:    map[string]bool{},
		}
		service.pending[conversationID] = entry
	}
	if projectID != "" {
		entry.projectID = projectID
	}
	if event != "" {
		entry.events[event] = true
	}
	if entry.timer != nil {
		if delay == 0 {
			entry.timer.Reset(0)
		}
		service.mu.Unlock()
		return
	}
	entry.timer = time.AfterFunc(delay, func() {
		service.mu.Lock()
		current := service.pending[conversationID]
		delete(service.pending, conversationID)
		service.mu.Unlock()
		if current == nil {
			return
		}
		service.wg.Add(1)
		defer service.wg.Done()
		ctx := service.backgroundContext()
		if ctx.Err() != nil {
			return
		}
		if _, err := service.renderAndPublish(ctx, conversationID, current.events, "", false); err != nil {
			service.reportError(err)
		}
	})
	service.mu.Unlock()
}

func (service *Service) renderAndPublish(
	ctx context.Context,
	conversationID string,
	events map[string]bool,
	onlyProviderKind string,
	force bool,
) (*Update, error) {
	conv, err := service.options.Repository.GetConversation(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	kinds := service.registry.Kinds()
	cfg := service.options.Settings.StatusBar(kinds)
	nowMs := service.now().UnixMilli()

	if !cfg.Enabled {
		update := &Update{
			ProjectID:      conv.ProjectID,
			ConversationID: conv.ID,
			Items:          []ItemView{},
			UpdatedAt:      nowMs,
		}
		service.publishUpdate(update, false)
		return update, nil
	}

	sbCtx, err := service.buildContext(ctx, conv)
	if err != nil {
		return nil, err
	}
	locale := service.options.Settings.Locale()
	items := make([]ItemView, 0, len(cfg.Entries))

	for _, entry := range cfg.Entries {
		if !entry.Enabled {
			continue
		}
		if !scopeMatches(entry.Scope, conv.Role) {
			continue
		}
		if settings.IsBuiltinStatusBarID(entry.ID) {
			if entry.ID == "builtin.cost" && !service.options.Settings.ModelShowCost() {
				continue
			}
			if rendered := renderBuiltinItem(entry.ID, sbCtx, entry.Align, locale); rendered != nil {
				items = append(items, *rendered)
			}
			continue
		}
		kind, isPlugin := settings.StatusBarPluginKind(entry.ID)
		if !isPlugin {
			continue
		}
		provider, exists := service.registry.Get(kind)
		if !exists {
			continue
		}
		if !scopeMatches(provider.Scope, conv.Role) {
			continue
		}
		forceThis := force && (onlyProviderKind == "" || onlyProviderKind == kind)
		rendered := service.resolvePluginItems(ctx, provider, sbCtx, entry.Align, events, forceThis)
		items = append(items, rendered...)
	}

	update := &Update{
		ProjectID:      conv.ProjectID,
		ConversationID: conv.ID,
		Items:          items,
		UpdatedAt:      nowMs,
	}
	service.publishUpdate(update, true)
	return update, nil
}

func (service *Service) publishUpdate(update *Update, retain bool) {
	if service.options.State == nil || update == nil {
		return
	}
	_ = service.options.State.Set(realtime.Update{
		Kind:           "statusBar",
		ProjectID:      update.ProjectID,
		ConversationID: update.ConversationID,
		Value:          update,
	}, retain)
}

func scopeMatches(scope, role string) bool {
	switch scope {
	case "", ScopeAll:
		return true
	case ScopeThread:
		return role == "thread"
	case ScopeCoordinator:
		return role == "coordinator"
	default:
		return true
	}
}

func (service *Service) buildContext(ctx context.Context, conv core.ConversationView) (sdk.StatusBarContext, error) {
	project, err := service.options.Repository.GetProject(ctx, conv.ProjectID)
	if err != nil {
		return sdk.StatusBarContext{}, err
	}
	var threadView *core.ThreadView
	threadModel := ""
	threadEffort := ""
	if conv.Role == "thread" {
		if tv, tvErr := service.options.Repository.GetThread(ctx, conv.ID); tvErr == nil {
			threadView = &tv
			threadModel, _ = tv.Model.(string)
			threadEffort, _ = tv.Effort.(string)
		}
	}

	activeThreads := 0
	if conv.Role == "coordinator" {
		if activity, actErr := service.options.Repository.ProjectActivity(ctx, conv.ProjectID); actErr == nil {
			for _, item := range activity.Threads {
				if item.Status == "running" {
					activeThreads++
				}
			}
		}
	}

	var overrides *projectsettings.Models = &project.Settings.Models
	modelObj := service.options.Settings.ConversationModelForProject(conv.Role, threadModel, threadEffort, overrides)
	modelID, _ := modelObj["id"].(string)
	effort, _ := modelObj["effort"].(string)
	compactAt, _ := asInt64(modelObj["compactAt"])
	if conv.Turn != nil {
		if m, ok := conv.Turn.Model.(string); ok && m != "" {
			modelID = m
		}
	}

	stateName := "idle"
	switch {
	case conv.Turn != nil:
		stateName = "running"
	case conv.PendingSeq > 0:
		stateName = "queued"
	case conv.Wait != nil:
		stateName = "waiting"
	}

	sbCtx := sdk.StatusBarContext{
		Project: sdk.StatusBarProjectContext{
			ID:            project.ID,
			Name:          project.Name,
			ActiveThreads: activeThreads,
		},
		Conversation: sdk.StatusBarConversationContext{
			ID:            conv.ID,
			Role:          conv.Role,
			State:         stateName,
			Model:         modelID,
			ModelLabel:    modelID,
			Effort:        effort,
			ContextTokens: conv.ContextTokens,
			CompactAt:     compactAt,
			Compactions:   conv.Compactions,
			Usage:         extractUsageContext(conv.Usage),
		},
		Metrics: service.metricsSnapshot(ctx, conv),
	}

	if threadView != nil {
		tc := &sdk.StatusBarThreadContext{
			ID:    threadView.ID,
			Title: threadView.Title,
			Stage: threadView.Stage,
		}
		if threadView.Workspace != nil && !threadView.Workspace.Removed {
			if b, ok := threadView.Workspace.Branch.(string); ok {
				tc.Branch = b
			}
		}
		if changesMap, ok := threadView.Changes.(map[string]any); ok {
			files, _ := asInt64(changesMap["files"])
			added, _ := asInt64(changesMap["added"])
			removed, _ := asInt64(changesMap["removed"])
			if files > 0 || added > 0 || removed > 0 {
				tc.Changes = &sdk.StatusBarChangesContext{
					Files:   int(files),
					Added:   int(added),
					Removed: int(removed),
				}
			}
		}
		if prMap, ok := threadView.PullRequest.(map[string]any); ok {
			number, _ := asInt64(prMap["number"])
			stateStr, _ := prMap["state"].(string)
			draft, _ := prMap["draft"].(bool)
			urlStr, _ := prMap["url"].(string)
			if number > 0 {
				tc.PullRequest = &sdk.StatusBarPRContext{
					Number: int(number),
					State:  stateStr,
					Draft:  draft,
					URL:    urlStr,
				}
			}
		}
		sbCtx.Thread = tc
	}
	return sbCtx, nil
}

func (service *Service) metricsSnapshot(ctx context.Context, conv core.ConversationView) *sdk.StatusBarMetricsContext {
	service.mu.Lock()
	m := service.metrics[conv.ID]
	needHydrate := m == nil || !m.hydrated
	service.mu.Unlock()

	if needHydrate {
		service.hydrateLastStepMetrics(ctx, conv.ProjectID, conv.ID)
	}

	nowMs := service.now().UnixMilli()
	service.mu.Lock()
	defer service.mu.Unlock()
	m = service.metrics[conv.ID]
	if m == nil {
		return nil
	}
	out := &sdk.StatusBarMetricsContext{
		Steps:        m.turnSteps,
		OutputTokens: m.lastStepOutputTokens,
		Streaming:    m.streaming,
	}
	if m.lastTTFTMs != nil {
		v := *m.lastTTFTMs
		out.TTFTMs = &v
	}
	if m.streaming && m.stepFirstOutputAt == nil && m.stepStartedAt > 0 {
		wait := max(int64(0), nowMs-m.stepStartedAt)
		out.WaitingFirstTokenMs = &wait
	}
	if m.lastTPS != nil {
		v := *m.lastTPS
		out.TPS = &v
	}
	if m.streaming && m.liveTPS != nil {
		v := *m.liveTPS
		out.LiveTPS = &v
	}
	if m.turnOutputTokens > 0 && m.turnOutputDurationMs >= 50 {
		avg := float64(m.turnOutputTokens) * 1000.0 / float64(m.turnOutputDurationMs)
		out.AvgTPS = &avg
	}
	if m.lastStepDurationMs != nil {
		v := *m.lastStepDurationMs
		out.StepDurationMs = &v
	}
	if m.turnStartedAt > 0 && conv.Turn != nil {
		dur := max(int64(0), nowMs-m.turnStartedAt)
		out.TurnDurationMs = &dur
	}
	if out.TTFTMs == nil && out.WaitingFirstTokenMs == nil && out.TPS == nil && out.LiveTPS == nil && out.AvgTPS == nil {
		return nil
	}
	return out
}

func (service *Service) hydrateLastStepMetrics(ctx context.Context, projectID, conversationID string) {
	var rawData string
	var at int64
	err := service.options.Repository.Store.DB().QueryRowContext(
		ctx,
		`SELECT data, at FROM events WHERE project_id = ? AND type = 'turn.step' AND json_extract(data, '$.conversationId') = ? ORDER BY seq DESC LIMIT 1`,
		projectID, conversationID,
	).Scan(&rawData, &at)

	service.mu.Lock()
	m := service.ensureMetricsLocked(conversationID)
	if m.hydrated {
		service.mu.Unlock()
		return
	}
	m.hydrated = true
	service.mu.Unlock()

	if err != nil || rawData == "" {
		return
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(rawData), &data); err != nil {
		return
	}
	service.applyStepEventMetrics(conversationID, data, at)
}

func pluginCacheKey(provider sdk.StatusBarProvider, sbCtx sdk.StatusBarContext) string {
	switch provider.CacheScope {
	case CacheScopeGlobal:
		return provider.Kind + ":global"
	case CacheScopeProject:
		return provider.Kind + ":project:" + sbCtx.Project.ID
	default:
		return provider.Kind + ":conversation:" + sbCtx.Conversation.ID
	}
}

func pluginMatchesEvents(provider sdk.StatusBarProvider, events map[string]bool) bool {
	if len(events) == 0 || events["init"] || events["manual"] || events["settings.changed"] || events["project.updated"] {
		return true
	}
	if len(provider.Events) == 0 {
		// By default, plugins do not re-execute on 300ms stream ticks unless they opt in.
		for ev := range events {
			if ev != "stream" {
				return true
			}
		}
		return false
	}
	for _, subscribed := range provider.Events {
		if events[subscribed] {
			return true
		}
	}
	return false
}

func (service *Service) resolvePluginItems(
	ctx context.Context,
	provider sdk.StatusBarProvider,
	sbCtx sdk.StatusBarContext,
	defaultAlign string,
	events map[string]bool,
	force bool,
) []ItemView {
	values := service.options.Settings.StatusBarProviderValues(provider.Kind, provider.Settings)
	if !service.registry.Ready(provider.Kind, values) {
		return nil
	}

	key := pluginCacheKey(provider, sbCtx)
	now := service.now()
	ttl := time.Duration(provider.MinIntervalSec) * time.Second
	if provider.UsesNetwork && ttl < time.Duration(MinNetworkIntervalSec)*time.Second {
		ttl = time.Duration(MinNetworkIntervalSec) * time.Second
	}
	entryProjectID := ""
	if provider.CacheScope != CacheScopeGlobal {
		entryProjectID = sbCtx.Project.ID
	}

	service.mu.Lock()
	entry := service.pluginCache[key]
	if entry == nil {
		entry = &pluginCacheEntry{
			gen:       service.cacheGen,
			projectID: entryProjectID,
		}
		service.pluginCache[key] = entry
	}

	if entry.hasValue {
		age := now.Sub(entry.fetchedAt)
		if force {
			if provider.UsesNetwork && age < forceNetworkCooldown {
				cached := cloneItemsWithAlign(entry.items, defaultAlign)
				service.mu.Unlock()
				return cached
			}
		} else {
			if ttl > 0 && age < ttl {
				cached := cloneItemsWithAlign(entry.items, defaultAlign)
				service.mu.Unlock()
				return cached
			}
			if ttl == 0 && !pluginMatchesEvents(provider, events) {
				cached := cloneItemsWithAlign(entry.items, defaultAlign)
				service.mu.Unlock()
				return cached
			}
			if !entry.nextRetryAt.IsZero() && now.Before(entry.nextRetryAt) {
				cached := cloneItemsWithAlign(entry.items, defaultAlign)
				service.mu.Unlock()
				return cached
			}
		}
	} else if !force && !entry.nextRetryAt.IsZero() && now.Before(entry.nextRetryAt) {
		service.mu.Unlock()
		return nil
	}

	if entry.inFlight {
		if force {
			waitCh := make(chan struct{})
			entry.waiters = append(entry.waiters, waitCh)
			service.mu.Unlock()
			select {
			case <-waitCh:
			case <-ctx.Done():
			}
			service.mu.Lock()
			if entry.invalidated || service.pluginCache[key] != entry {
				service.mu.Unlock()
				return nil
			}
			cached := cloneItemsWithAlign(entry.items, defaultAlign)
			service.mu.Unlock()
			return cached
		}
		var stale []ItemView
		if entry.hasValue && (ttl == 0 || now.Sub(entry.fetchedAt) <= ttl*maxStaleCacheMultiplier) {
			stale = cloneItemsWithAlign(entry.items, defaultAlign)
		}
		service.mu.Unlock()
		return stale
	}

	// Non-blocking async fetch for network plugins during background/stream renders
	// so built-in TTFT/TPS never stalls on external HTTP calls.
	if provider.UsesNetwork && !force {
		entry.inFlight = true
		fetchGen := entry.gen
		var stale []ItemView
		if entry.hasValue && now.Sub(entry.fetchedAt) <= ttl*maxStaleCacheMultiplier {
			stale = cloneItemsWithAlign(entry.items, defaultAlign)
		}
		service.mu.Unlock()
		service.launchAsyncPluginFetch(provider, key, entry, fetchGen, sbCtx, values, defaultAlign)
		return stale
	}

	entry.inFlight = true
	fetchGen := entry.gen
	service.mu.Unlock()

	timeout := localPluginTimeout
	if provider.UsesNetwork {
		timeout = networkPluginTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	items, err := executePluginRender(runCtx, provider, sbCtx, defaultAlign, values)
	applied := service.finishPluginFetch(provider, key, entry, fetchGen, ttl, items, err)
	if !applied {
		return nil
	}
	if err != nil {
		service.mu.Lock()
		var stale []ItemView
		if !entry.invalidated && service.pluginCache[key] == entry && entry.hasValue &&
			(ttl == 0 || service.now().Sub(entry.fetchedAt) <= ttl*maxStaleCacheMultiplier) {
			stale = cloneItemsWithAlign(entry.items, defaultAlign)
		}
		service.mu.Unlock()
		return stale
	}
	return cloneItemsWithAlign(items, defaultAlign)
}

func (service *Service) launchAsyncPluginFetch(
	provider sdk.StatusBarProvider,
	key string,
	entry *pluginCacheEntry,
	expectedGen uint64,
	sbCtx sdk.StatusBarContext,
	values map[string]any,
	defaultAlign string,
) {
	service.wg.Add(1)
	go func() {
		defer service.wg.Done()
		bg := service.backgroundContext()
		if bg.Err() != nil {
			service.finishPluginFetch(provider, key, entry, expectedGen, time.Duration(provider.MinIntervalSec)*time.Second, nil, bg.Err())
			return
		}
		runCtx, cancel := context.WithTimeout(bg, networkPluginTimeout)
		defer cancel()
		ttl := time.Duration(max(provider.MinIntervalSec, MinNetworkIntervalSec)) * time.Second
		items, err := executePluginRender(runCtx, provider, sbCtx, defaultAlign, values)
		applied := service.finishPluginFetch(provider, key, entry, expectedGen, ttl, items, err)
		if !applied || err != nil {
			return
		}
		// Trigger re-render for affected tracked conversations.
		service.mu.Lock()
		targets := make([]struct{ projectID, convID string }, 0, 4)
		for convID, tracked := range service.tracked {
			switch provider.CacheScope {
			case CacheScopeGlobal:
				targets = append(targets, struct{ projectID, convID string }{tracked.projectID, convID})
			case CacheScopeProject:
				if tracked.projectID == sbCtx.Project.ID {
					targets = append(targets, struct{ projectID, convID string }{tracked.projectID, convID})
				}
			default:
				if convID == sbCtx.Conversation.ID {
					targets = append(targets, struct{ projectID, convID string }{tracked.projectID, convID})
				}
			}
		}
		service.mu.Unlock()
		for _, target := range targets {
			service.scheduleRender(target.projectID, target.convID, "plugin.fetched", 0)
		}
	}()
}

func executePluginRender(
	ctx context.Context,
	provider sdk.StatusBarProvider,
	sbCtx sdk.StatusBarContext,
	defaultAlign string,
	values map[string]any,
) (items []ItemView, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			items = nil
			err = errors.New("status bar provider panicked")
		}
	}()
	raw, err := provider.Render(ctx, sbCtx, cloneSettingsMap(values))
	if err != nil {
		return nil, err
	}
	return SanitizePluginItems(provider.Kind, defaultAlign, raw), nil
}

func (service *Service) finishPluginFetch(
	provider sdk.StatusBarProvider,
	key string,
	target *pluginCacheEntry,
	expectedGen uint64,
	ttl time.Duration,
	items []ItemView,
	err error,
) bool {
	now := service.now()
	service.mu.Lock()
	current := service.pluginCache[key]
	if target == nil || current != target || target.invalidated || target.gen != expectedGen {
		var stray []chan struct{}
		if target != nil {
			target.inFlight = false
			stray = target.waiters
			target.waiters = nil
		}
		service.mu.Unlock()
		closeWaiters(stray)
		return false
	}
	target.inFlight = false
	waiters := target.waiters
	target.waiters = nil

	if err != nil {
		target.failures++
		target.lastError = cleanSingleLine(err.Error(), 240)
		service.providerErr[provider.Kind] = target.lastError
		baseBackoff := ttl
		if baseBackoff < time.Duration(MinNetworkIntervalSec)*time.Second {
			baseBackoff = time.Duration(MinNetworkIntervalSec) * time.Second
		}
		shift := min(target.failures-1, 4)
		backoff := min(baseBackoff*(1<<shift), maxFailureBackoff)
		target.nextRetryAt = now.Add(backoff)
	} else {
		target.items = items
		target.fetchedAt = now
		target.hasValue = true
		target.failures = 0
		target.lastError = ""
		target.nextRetryAt = time.Time{}
		delete(service.providerErr, provider.Kind)
	}
	service.mu.Unlock()

	closeWaiters(waiters)
	return true
}

func cloneItemsWithAlign(items []ItemView, defaultAlign string) []ItemView {
	if len(items) == 0 {
		return nil
	}
	out := make([]ItemView, len(items))
	for i, item := range items {
		copyItem := item
		if copyItem.Align == "" {
			copyItem.Align = sanitizeAlign(defaultAlign, "right")
		}
		out[i] = copyItem
	}
	return out
}

func extractUsageContext(raw map[string]any) *sdk.StatusBarUsageContext {
	if len(raw) == 0 {
		return nil
	}
	input, _ := asInt64(raw["input"])
	output, _ := asInt64(raw["output"])
	cached, _ := asInt64(raw["cached"])
	cacheWrite, _ := asInt64(raw["cacheWrite"])
	reasoning, _ := asInt64(raw["reasoning"])
	var cost map[string]float64
	if rawCost, ok := raw["cost"].(map[string]any); ok && len(rawCost) > 0 {
		cost = map[string]float64{}
		for cur, v := range rawCost {
			if amount, ok := asFloat64(v); ok && amount > 0 {
				cost[cur] = amount
			}
		}
		if len(cost) == 0 {
			cost = nil
		}
	}
	if input == 0 && output == 0 && cached == 0 && cacheWrite == 0 && reasoning == 0 && len(cost) == 0 {
		return nil
	}
	return &sdk.StatusBarUsageContext{
		Input:      input,
		Output:     output,
		Cached:     cached,
		CacheWrite: cacheWrite,
		Reasoning:  reasoning,
		Cost:       cost,
	}
}

func asInt64(v any) (int64, bool) {
	switch typed := v.(type) {
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return 0, false
		}
		return int64(typed), true
	default:
		return 0, false
	}
}

func asFloat64(v any) (float64, bool) {
	switch typed := v.(type) {
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return 0, false
		}
		return typed, true
	case int64:
		return float64(typed), true
	case int:
		return float64(typed), true
	default:
		return 0, false
	}
}
