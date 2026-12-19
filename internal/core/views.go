package core

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/projectsettings"
)

type ProjectView struct {
	ID              string                   `json:"id"`
	Name            string                   `json:"name"`
	Unnamed         bool                     `json:"unnamed"`
	CoordinatorID   string                   `json:"coordinatorId"`
	CreatedAt       int64                    `json:"createdAt"`
	UpdatedAt       int64                    `json:"updatedAt"`
	NeedsMe         int                      `json:"needsMe"`
	RunningTurns    int64                    `json:"runningTurns,omitempty"`
	Source          any                      `json:"source"`
	FileSources     *FileSourceSet           `json:"fileSources,omitempty"`
	References      any                      `json:"references"`
	Slots           any                      `json:"slots"`
	MCP             any                      `json:"mcp"`
	Settings        projectsettings.Settings `json:"settings"`
	Detected        any                      `json:"detected"`
	AutopilotPaused bool                     `json:"autopilotPaused"`
	Usage           map[string]any           `json:"usage"`
}

type WorkspaceView struct {
	SourceID string `json:"sourceId,omitempty"`
	Label    string `json:"label"`
	Branch   any    `json:"branch"`
	Base     any    `json:"base"`
	Removed  bool   `json:"removed"`
	Parked   bool   `json:"parked"`
}
type AsideView struct {
	Until  int64  `json:"until"`
	Reason string `json:"reason"`
	By     string `json:"by"`
	Due    bool   `json:"due"`
}
type StoppedView struct {
	Reason string `json:"reason"`
	By     string `json:"by"`
	At     int64  `json:"at"`
}
type ReviewView struct {
	ReviewerID string `json:"reviewerId"`
	Rounds     int64  `json:"rounds"`
	Reviewing  bool   `json:"reviewing"`
}
type Progress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}
type ThreadView struct {
	ID              string         `json:"id"`
	ProjectID       string         `json:"projectId"`
	Title           string         `json:"title"`
	NodeID          any            `json:"nodeId"`
	Stage           string         `json:"stage"`
	LastReport      any            `json:"lastReport"`
	LastSummary     any            `json:"lastSummary"`
	LastHeadline    any            `json:"lastHeadline"`
	LastArtifacts   any            `json:"lastArtifacts"`
	Workspace       *WorkspaceView `json:"workspace"`
	Merged          any            `json:"merged"`
	Archived        bool           `json:"archived"`
	Changes         any            `json:"changes"`
	PullRequest     any            `json:"pullRequest"`
	Aside           *AsideView     `json:"aside"`
	Stopped         *StoppedView   `json:"stopped"`
	References      any            `json:"references"`
	EndedReferences any            `json:"endedReferences"`
	Model           any            `json:"model"`
	Effort          any            `json:"effort"`
	BranchSlug      any            `json:"branchSlug"`
	Usage           map[string]any `json:"usage"`
	Progress        *Progress      `json:"progress"`
	Doing           any            `json:"doing"`
	CreatedAt       int64          `json:"createdAt"`
	UpdatedAt       int64          `json:"updatedAt"`
	ActiveAt        int64          `json:"activeAt"`
	ReviewOf        any            `json:"reviewOf"`
	Review          *ReviewView    `json:"review"`
	Auto            bool           `json:"auto"`
	AutopilotHeld   any            `json:"autopilotHeld"`
	needsUser       bool
}
type AttentionView struct {
	ID             string   `json:"id"`
	ProjectID      string   `json:"projectId"`
	ThreadID       any      `json:"threadId"`
	JoinedBy       []string `json:"joinedBy"`
	Block          any      `json:"block"`
	MessageID      any      `json:"messageId"`
	ConversationID any      `json:"conversationId"`
	CreatedAt      int64    `json:"createdAt"`
}
type NeedsMeThreadSummary struct {
	ID            string       `json:"id"`
	ProjectID     string       `json:"projectId"`
	Title         string       `json:"title"`
	Stage         string       `json:"stage"`
	LastHeadline  any          `json:"lastHeadline"`
	LastArtifacts any          `json:"lastArtifacts"`
	Aside         *AsideView   `json:"aside"`
	Review        *ReviewView  `json:"review"`
	Stopped       *StoppedView `json:"stopped"`
	AutopilotHeld any          `json:"autopilotHeld"`
}
type AllNeedsMeItem struct {
	ProjectID   string `json:"projectId"`
	ProjectName string `json:"projectName"`
	Item        object `json:"item"`
	At          int64  `json:"at"`
}
type AllNeedsMeResult struct {
	Items   []AllNeedsMeItem                `json:"items"`
	Threads map[string]NeedsMeThreadSummary `json:"threads"`
}
type ProjectDetail struct {
	Project ProjectView  `json:"project"`
	Threads []ThreadView `json:"threads"`
	NeedsMe []object     `json:"needsMe"`
}

type ProjectDetailDelta struct {
	Project   ProjectView
	Threads   []ThreadView
	NeedsMe   []object
	Partial   bool
	Seq       int64
	At        int64
	ThreadIDs []string
}

// Reader queries a consistent SQLite snapshot across the related views. It owns
// no caches, so deleting projects also releases their data from the read path.
type Reader struct {
	DB          *sql.DB
	Now         func() time.Time
	blobsDir    string
	flushSearch func(context.Context) error
}

func (reader Reader) ensureSearchReady(ctx context.Context) error {
	if reader.flushSearch == nil {
		return nil
	}
	return reader.flushSearch(ctx)
}

func (reader Reader) now() int64 {
	if reader.Now != nil {
		return reader.Now().UnixMilli()
	}
	return time.Now().UnixMilli()
}

func (reader Reader) snapshot(ctx context.Context, read func(*sql.Tx) error) error {
	tx, err := reader.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = read(tx)
	if err == nil {
		err = tx.Commit()
	}
	if errors.Is(err, sql.ErrTxDone) && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

const (
	archiveLandedAfterMs = int64(24 * time.Hour / time.Millisecond)
	archiveIdleAfterMs   = int64(7 * 24 * time.Hour / time.Millisecond)
)

func threadArchivedAt(row record, stage string, activeAt, at int64) bool {
	if stage != "done" {
		return false
	}
	if row.present("landed_at") &&
		row.integer("landed_at") >= row.integer("reported_at") &&
		row.integer("user_at") <= row.integer("landed_at") &&
		at-row.integer("landed_at") >= archiveLandedAfterMs {
		return true
	}
	return at-activeAt >= archiveIdleAfterMs
}

const threadSelect = `SELECT t.*, c.turn_id, c.pending_seq, c.last_outcome, c.last_turn_at,
 c.wait_id, c.input_tokens, c.output_tokens, c.cached_tokens, c.cache_write_tokens,
 c.reasoning_tokens, c.cost_usd, c.cost_cny, c.incomplete_tokens, c.incomplete_cache, c.turn_started_at,
 td.items AS todo_items, td.updated_at AS todo_at,
 (SELECT max(m.created_at) FROM messages m WHERE m.conversation_id = t.id) AS message_at,
 (SELECT e.at FROM events e WHERE e.seq = (SELECT tr.seq FROM transcript tr
 WHERE tr.conversation_id = t.id ORDER BY tr.id DESC LIMIT 1)) AS transcript_at,
 (SELECT json_group_array(json_object('id', ar.id, 'kind', ar.kind, 'title', ar.title))
 FROM (SELECT ar.id, ar.kind, ar.title FROM json_each(t.last_artifacts) j
 JOIN artifacts ar ON ar.id = j.value AND ar.project_id = t.project_id ORDER BY j.key) ar) AS report_artifacts,
 (SELECT count(*) FROM attentions a WHERE a.closed = 0 AND (a.thread_id = t.id OR EXISTS
 (SELECT 1 FROM attention_waiters w WHERE w.attention_id = a.id AND w.thread_id = t.id))) AS open_attentions
 FROM threads t LEFT JOIN conversations c ON c.id = t.id LEFT JOIN todos td ON td.conversation_id = t.id`

func toThread(row record, now int64) (ThreadView, error) {
	view := ThreadView{
		ID: row.text("id"), ProjectID: row.text("project_id"), Title: row.text("title"), NodeID: row["node_id"], LastReport: row["last_report"], LastSummary: row["last_summary"], LastHeadline: row["last_headline"], Model: row["model"], Effort: row["effort"], BranchSlug: row["branch_slug"], Usage: usage(row), CreatedAt: row.integer("created_at"), UpdatedAt: row.integer("updated_at"), ReviewOf: row["review_of"], Auto: row.flag("auto"), AutopilotHeld: row["autopilot_held"],
	}
	for _, field := range []struct {
		key      string
		target   *any
		fallback any
	}{
		{"merged", &view.Merged, nil}, {"pull_request", &view.PullRequest, nil}, {"report_artifacts", &view.LastArtifacts, []any{}},
		{"changes", &view.Changes, nil}, {"reference_sources", &view.References, []any{}}, {"reference_ended", &view.EndedReferences, []any{}},
	} {
		value, err := row.json(field.key, field.fallback)
		if err != nil {
			return ThreadView{}, err
		}
		*field.target = value
	}
	merged, _ := view.Merged.(map[string]any)
	pullRequest, _ := view.PullRequest.(map[string]any)
	facts := threadStageFacts(row, merged, pullRequest)
	view.Stage = ThreadStage(facts)
	view.needsUser = facts.needsUser(view.Stage)
	view.ActiveAt = max(row.integer("updated_at"), row.integer("message_at"), row.integer("transcript_at"), row.integer("todo_at"), row.integer("turn_started_at"))
	view.Archived = threadArchivedAt(row, view.Stage, view.ActiveAt, now)
	if row.present("workspace_label") {
		view.Workspace = &WorkspaceView{SourceID: row.text("workspace_source_id"), Label: row.text("workspace_label"), Branch: row["workspace_branch"], Base: row["workspace_base"], Removed: row.flag("workspace_removed"), Parked: row.flag("workspace_parked")}
	}
	if row.present("aside_until") {
		view.Aside = &AsideView{Until: row.integer("aside_until"), Reason: row.text("aside_reason"), By: row.text("aside_by"), Due: row.flag("aside_due")}
	}
	if row.present("stopped_reason") {
		by := row.text("stopped_by")
		if !row.present("stopped_by") {
			by = "user"
		}
		view.Stopped = &StoppedView{Reason: row.text("stopped_reason"), By: by, At: row.integer("stopped_at")}
	}
	if row.text("reviewer_id") != "" {
		view.Review = &ReviewView{ReviewerID: row.text("reviewer_id"), Rounds: row.integer("review_rounds"), Reviewing: row.flag("reviewing")}
	}
	progress, doing, err := readTodoProgress(row)
	if err != nil {
		return ThreadView{}, err
	}
	view.Progress, view.Doing = progress, doing
	return view, nil
}

func readTodoProgress(row record) (*Progress, any, error) {
	todos, err := row.json("todo_items", []any{})
	if err != nil {
		return nil, nil, err
	}
	items, _ := todos.([]any)
	if len(items) == 0 {
		return nil, nil, nil
	}
	progress := &Progress{Total: len(items)}
	var doing any
	for _, item := range items {
		todo, _ := item.(map[string]any)
		switch todo["status"] {
		case "done":
			progress.Done++
		case "doing":
			if doing == nil {
				doing = todo["label"]
			}
		}
	}
	return progress, doing, nil
}

func threadStageFacts(row record, merged, pullRequest map[string]any) StageFacts {
	mergedAt, _ := merged["at"].(float64)
	unreported := func(outcome string) bool {
		return !row.present("turn_id") && row.text("last_outcome") == outcome && row.present("last_turn_at") && row.integer("reported_at") < row.integer("last_turn_at")
	}
	return StageFacts{
		OpenAttentions: int(row.integer("open_attentions")), Started: row.flag("started"), LastReport: row.text("last_report"),
		TurnRunning: row.present("turn_id"), TurnPending: !row.present("turn_id") && row.integer("pending_seq") > 0,
		TurnFailed: !row.present("turn_id") && row.text("last_outcome") == "failed", TurnCancelled: unreported("cancelled"), Unreported: unreported("completed"), Waiting: row.present("wait_id"),
		ChecksGaveUp: row.integer("check_failures") >= 3, Stopped: row.present("stopped_reason"),
		Landed:   merged != nil && (int64(mergedAt) >= row.integer("reported_at") || merged["head"] == row["reported_head"]) || pullRequest["state"] == "merged",
		HostedPR: pullRequest["state"] == "open" || pullRequest["state"] == "closed",
		Reviewed: row.present("reviewed_at") && row.integer("reviewed_at") >= row.integer("reported_at"), UnderReview: row.flag("reviewing"), Reviewer: row.present("review_of"),
	}
}

func listThreads(ctx context.Context, db queryer, projectID string, now int64) ([]ThreadView, error) {
	rows, err := records(ctx, db, threadSelect+" WHERE t.project_id = ? ORDER BY t.id", projectID)
	if err != nil {
		return nil, err
	}
	views := make([]ThreadView, 0, len(rows))
	for _, row := range rows {
		view, err := toThread(row, now)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	return views, nil
}
func (reader Reader) ListThreads(ctx context.Context, projectID string) ([]ThreadView, error) {
	return listThreads(ctx, reader.DB, projectID, reader.now())
}
func (reader Reader) GetThread(ctx context.Context, threadID string) (ThreadView, error) {
	rows, err := records(ctx, reader.DB, threadSelect+" WHERE t.id = ?", threadID)
	if err != nil {
		return ThreadView{}, err
	}
	if len(rows) == 0 {
		return ThreadView{}, domainerr.NotFound(threadID)
	}
	return toThread(rows[0], reader.now())
}

// ListThreadsByIDs loads a batch of threads in a single read-only snapshot,
// avoiding per-thread N+1 lookups across worktree and listing flows.
func (reader Reader) ListThreadsByIDs(ctx context.Context, ids []string) (map[string]ThreadView, error) {
	result := map[string]ThreadView{}
	if len(ids) == 0 {
		return result, nil
	}
	unique := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return result, nil
	}
	const chunkSize = 200
	now := reader.now()
	err := reader.snapshot(ctx, func(tx *sql.Tx) error {
		for start := 0; start < len(unique); start += chunkSize {
			end := min(start+chunkSize, len(unique))
			chunk := unique[start:end]
			placeholders := make([]string, len(chunk))
			args := make([]any, len(chunk))
			for i, id := range chunk {
				placeholders[i] = "?"
				args[i] = id
			}
			rows, err := records(ctx, tx, threadSelect+" WHERE t.id IN ("+strings.Join(placeholders, ",")+")", args...)
			if err != nil {
				return err
			}
			for _, row := range rows {
				view, err := toThread(row, now)
				if err != nil {
					return err
				}
				result[view.ID] = view
			}
		}
		return nil
	})
	return result, err
}

func openAttentions(ctx context.Context, db queryer, projectID string) ([]AttentionView, error) {
	rows, err := records(ctx, db, "SELECT * FROM attentions WHERE project_id = ? AND closed = 0 ORDER BY id", projectID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []AttentionView{}, nil
	}
	waiterRows, err := records(ctx, db, `SELECT w.attention_id, w.thread_id
	 FROM attention_waiters w
	 JOIN attentions a ON a.id = w.attention_id
	 WHERE a.project_id = ? AND a.closed = 0
	 ORDER BY w.rowid`, projectID)
	if err != nil {
		return nil, err
	}
	waitersByAttention := make(map[string][]string, len(rows))
	for _, waiter := range waiterRows {
		attID := waiter.text("attention_id")
		waitersByAttention[attID] = append(waitersByAttention[attID], waiter.text("thread_id"))
	}
	views := make([]AttentionView, 0, len(rows))
	for _, row := range rows {
		block, err := row.json("block", nil)
		if err != nil {
			return nil, err
		}
		attID := row.text("id")
		ownerID := row.text("thread_id")
		hasOwner := row.present("thread_id")
		joined := []string{}
		for _, threadID := range waitersByAttention[attID] {
			if !hasOwner || threadID != ownerID {
				joined = append(joined, threadID)
			}
		}
		views = append(views, AttentionView{ID: attID, ProjectID: row.text("project_id"), ThreadID: row["thread_id"], JoinedBy: joined, Block: block, MessageID: row["message_id"], ConversationID: row["conversation_id"], CreatedAt: row.integer("created_at")})
	}
	return views, nil
}

func needsMe(ctx context.Context, db queryer, projectID string, threads []ThreadView) ([]object, error) {
	attentions, err := openAttentions(ctx, db, projectID)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(threads))
	asked := map[string]bool{}
	for _, thread := range threads {
		known[thread.ID] = true
	}
	items := attentionNeedsItems(attentions, known, asked)
	for _, thread := range threads {
		if (thread.needsUser || thread.Aside != nil && thread.Aside.Due) && !asked[thread.ID] && (thread.ReviewOf == nil || thread.ReviewOf == "") {
			items = append(items, object{"kind": "thread", "threadId": thread.ID})
		}
	}
	return items, nil
}

const (
	needsMeReadyReviewPredicate = `coalesce(review_of, '') = '' AND last_report = 'ready' AND stopped_reason IS NULL
	 AND reviewing = 0
	 AND (reviewed_at IS NULL OR reviewed_at < coalesce(reported_at, 0))
	 AND (merged IS NULL OR coalesce(CAST(json_extract(merged, '$.at') AS INTEGER), 0) < coalesce(reported_at, 0))
	 AND coalesce(json_extract(pull_request, '$.state'), '') NOT IN ('open', 'closed', 'merged')`
	needsMeAsideDuePredicate = `coalesce(review_of, '') = '' AND aside_due = 1`
	needsMeConvPredicate     = `role = 'thread' AND turn_id IS NULL AND pending_seq = 0
	 AND (last_outcome = 'failed' OR (last_outcome IN ('completed', 'cancelled') AND unreported = 1))`
	needsMeCandidateColumns = `t.id, t.started, t.last_report, t.reported_at, t.reported_head,
	 t.merged, t.pull_request, t.check_failures, t.stopped_reason, t.reviewed_at, t.reviewing, t.aside_until, t.aside_due, t.review_of,
	 c.turn_id, c.pending_seq, c.last_turn_at, c.last_outcome, c.wait_id`
)

func needsMeCandidatesQuery(columns, scopeExpr, orderBy string) string {
	filter := ""
	if scopeExpr != "" {
		filter = scopeExpr + " AND "
	}
	query := `SELECT ` + columns + `
	 FROM (
	  SELECT project_id, id FROM threads WHERE ` + filter + needsMeReadyReviewPredicate + `
	  UNION
	  SELECT project_id, id FROM threads WHERE ` + filter + needsMeAsideDuePredicate + `
	  UNION
	  SELECT project_id, id FROM conversations WHERE ` + filter + needsMeConvPredicate + `
	 ) cand
	 JOIN threads t ON t.id = cand.id
	 LEFT JOIN conversations c ON c.id = t.id
	 WHERE coalesce(t.review_of, '') = ''`
	if orderBy != "" {
		query += " ORDER BY " + orderBy
	}
	return query
}

func needsMeLightweight(ctx context.Context, db queryer, projectID string, known map[string]bool) ([]object, error) {
	attentions, err := openAttentions(ctx, db, projectID)
	if err != nil {
		return nil, err
	}
	asked := map[string]bool{}
	items := attentionNeedsItems(attentions, known, asked)
	candidates, err := records(ctx, db, needsMeCandidatesQuery(needsMeCandidateColumns, "project_id = ?", "t.id"), projectID, projectID, projectID)
	if err != nil {
		return nil, err
	}
	for _, row := range candidates {
		id := row.text("id")
		if asked[id] {
			continue
		}
		merged, err := row.json("merged", nil)
		if err != nil {
			return nil, err
		}
		pull, err := row.json("pull_request", nil)
		if err != nil {
			return nil, err
		}
		facts := threadStageFacts(row, asObject(merged), asObject(pull))
		if facts.needsUser(ThreadStage(facts)) || row.present("aside_until") && row.flag("aside_due") {
			items = append(items, object{"kind": "thread", "threadId": id})
		}
	}
	return items, nil
}

func attentionNeedsItems(attentions []AttentionView, known, asked map[string]bool) []object {
	items := make([]object, 0, len(attentions))
	for _, attention := range attentions {
		var threadID any
		if id, ok := attention.ThreadID.(string); ok {
			asked[id] = true
			if known[id] {
				threadID = id
			}
		}
		joinedIDs := []string{}
		for _, id := range attention.JoinedBy {
			asked[id] = true
			if known[id] {
				joinedIDs = append(joinedIDs, id)
			}
		}
		items = append(items, object{"kind": "attention", "attention": attention, "threadId": threadID, "joinedIds": joinedIDs})
	}
	return items
}

const projectUsageColumns = `sum(input_tokens) AS input_tokens, sum(output_tokens) AS output_tokens,
 sum(cached_tokens) AS cached_tokens, sum(cache_write_tokens) AS cache_write_tokens,
 sum(reasoning_tokens) AS reasoning_tokens, sum(cost_usd) AS cost_usd, sum(cost_cny) AS cost_cny,
 max(incomplete_tokens) AS incomplete_tokens, max(incomplete_cache) AS incomplete_cache,
 count(turn_id) AS running_turns`

func toProject(ctx context.Context, db queryer, row record, needs int) (ProjectView, error) {
	rows, err := records(ctx, db, "SELECT "+projectUsageColumns+" FROM conversations WHERE project_id = ?", row["id"])
	if err != nil {
		return ProjectView{}, err
	}
	return toProjectWithUsage(row, needs, rows[0])
}

func toProjectWithUsage(row record, needs int, usageRow record) (ProjectView, error) {
	view := ProjectView{ID: row.text("id"), Name: row.text("name"), Unnamed: row.flag("unnamed"), CoordinatorID: row.text("coordinator_id"), CreatedAt: row.integer("created_at"), UpdatedAt: row.integer("updated_at"), NeedsMe: needs, Slots: row["slots"], AutopilotPaused: row.flag("autopilot_paused")}
	settings, err := projectsettings.Stored(row.text("settings"))
	if err != nil {
		return ProjectView{}, err
	}
	view.Settings = settings
	for _, field := range []struct {
		key      string
		target   *any
		fallback any
	}{
		{"source", &view.Source, nil}, {"reference_sources", &view.References, []any{}}, {"mcp", &view.MCP, []any{}}, {"detected", &view.Detected, object{"setup": nil, "check": nil}},
	} {
		value, err := row.json(field.key, field.fallback)
		if err != nil {
			return ProjectView{}, err
		}
		*field.target = value
	}
	view.FileSources, view.Source, err = readFileSources(view.Source)
	if err != nil {
		return ProjectView{}, err
	}
	view.Usage = usage(usageRow)
	view.RunningTurns = usageRow.integer("running_turns")
	return view, nil
}

func projectDetail(ctx context.Context, db queryer, projectID string, now int64) (ProjectDetail, error) {
	rows, err := records(ctx, db, "SELECT * FROM projects WHERE id = ?", projectID)
	if err != nil {
		return ProjectDetail{}, err
	}
	if len(rows) == 0 {
		return ProjectDetail{}, domainerr.NotFound(projectID)
	}
	threads, err := listThreads(ctx, db, projectID, now)
	if err != nil {
		return ProjectDetail{}, err
	}
	needs, err := needsMe(ctx, db, projectID, threads)
	if err != nil {
		return ProjectDetail{}, err
	}
	project, err := toProject(ctx, db, rows[0], len(needs))
	if err != nil {
		return ProjectDetail{}, err
	}
	return ProjectDetail{Project: project, Threads: threads, NeedsMe: needs}, nil
}
func (reader Reader) GetProjectDetail(ctx context.Context, projectID string) (result ProjectDetail, err error) {
	err = reader.snapshot(ctx, func(tx *sql.Tx) error { result, err = projectDetail(ctx, tx, projectID, reader.now()); return err })
	return
}

const archiveCandidateSelect = `SELECT t.id
 FROM threads t
 LEFT JOIN todos td ON td.conversation_id = t.id
 WHERE t.project_id = ?
  AND t.changed_seq <= ?
  AND t.last_report IN ('done', 'ready')
  AND (
   (t.landed_at IS NOT NULL AND t.landed_at > ? AND t.landed_at <= ?)
   OR (
    t.updated_at <= ?
    AND coalesce(td.updated_at, 0) <= ?
    AND max(
     t.updated_at,
     coalesce(t.user_at, 0),
     coalesce(td.updated_at, 0),
     coalesce((SELECT e.at FROM events e WHERE e.seq = t.changed_seq), 0)
    ) > ?
   )
  )`

func listThreadsChangedSince(ctx context.Context, db queryer, projectID string, sinceSeq, sinceAt, now int64) ([]ThreadView, error) {
	rows, err := records(ctx, db, threadSelect+" WHERE t.project_id = ? AND t.changed_seq > ? ORDER BY t.id", projectID, sinceSeq)
	if err != nil {
		return nil, err
	}
	views := make([]ThreadView, 0, len(rows))
	for _, row := range rows {
		view, err := toThread(row, now)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	if now > sinceAt {
		archivedRows, err := records(ctx, db, archiveCandidateSelect,
			projectID,
			sinceSeq,
			sinceAt-archiveLandedAfterMs,
			now-archiveLandedAfterMs,
			now-archiveIdleAfterMs,
			now-archiveIdleAfterMs,
			sinceAt-archiveIdleAfterMs,
		)
		if err != nil {
			return nil, err
		}
		if len(archivedRows) > 0 {
			ids := make([]string, 0, len(archivedRows))
			for _, row := range archivedRows {
				ids = append(ids, row.text("id"))
			}
			encodedIDs, err := json.Marshal(ids)
			if err != nil {
				return nil, err
			}
			extraRows, err := records(ctx, db, threadSelect+" WHERE t.id IN (SELECT value FROM json_each(?)) ORDER BY t.id", string(encodedIDs))
			if err != nil {
				return nil, err
			}
			added := false
			for _, row := range extraRows {
				view, err := toThread(row, now)
				if err != nil {
					return nil, err
				}
				if view.Archived != threadArchivedAt(row, view.Stage, view.ActiveAt, sinceAt) {
					views = append(views, view)
					added = true
				}
			}
			if added {
				slices.SortFunc(views, func(a, b ThreadView) int { return cmp.Compare(a.ID, b.ID) })
			}
		}
	}
	return views, nil
}

func (reader Reader) GetProjectDetailSince(ctx context.Context, projectID string, sinceSeq, sinceAt int64, canPartial bool) (result ProjectDetailDelta, err error) {
	err = reader.snapshot(ctx, func(tx *sql.Tx) error {
		now := reader.now()
		rows, err := records(ctx, tx, "SELECT * FROM projects WHERE id = ?", projectID)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return domainerr.NotFound(projectID)
		}
		var currentSeq int64
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(seq), 0) FROM events").Scan(&currentSeq); err != nil {
			return err
		}
		idRows, err := records(ctx, tx, "SELECT id FROM threads WHERE project_id = ? ORDER BY id", projectID)
		if err != nil {
			return err
		}
		threadIDs := make([]string, 0, len(idRows))
		known := make(map[string]bool, len(idRows))
		for _, row := range idRows {
			id := row.text("id")
			threadIDs = append(threadIDs, id)
			known[id] = true
		}
		partial := canPartial && sinceSeq >= 0 && sinceSeq <= currentSeq && sinceAt > 0 && now >= sinceAt
		var threads []ThreadView
		var needs []object
		if partial {
			threads, err = listThreadsChangedSince(ctx, tx, projectID, sinceSeq, sinceAt, now)
			if err != nil {
				return err
			}
			needs, err = needsMeLightweight(ctx, tx, projectID, known)
			if err != nil {
				return err
			}
		} else {
			threads, err = listThreads(ctx, tx, projectID, now)
			if err != nil {
				return err
			}
			needs, err = needsMe(ctx, tx, projectID, threads)
			if err != nil {
				return err
			}
		}
		project, err := toProject(ctx, tx, rows[0], len(needs))
		if err != nil {
			return err
		}
		result = ProjectDetailDelta{Project: project, Threads: threads, NeedsMe: needs, Partial: partial, Seq: currentSeq, At: now, ThreadIDs: threadIDs}
		return nil
	})
	return
}
func (reader Reader) GetProject(ctx context.Context, projectID string) (ProjectView, error) {
	return reader.readProject(ctx, projectID, true)
}

// Project settings and usage are sufficient for running a model step.
func (reader Reader) GetProjectForRun(ctx context.Context, projectID string) (ProjectView, error) {
	return reader.readProject(ctx, projectID, false)
}

func (reader Reader) readProject(ctx context.Context, projectID string, includeNeeds bool) (result ProjectView, err error) {
	err = reader.snapshot(ctx, func(tx *sql.Tx) error {
		rows, err := records(ctx, tx, "SELECT * FROM projects WHERE id = ?", projectID)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return domainerr.NotFound(projectID)
		}
		count := 0
		if includeNeeds {
			count, err = projectNeedsCount(ctx, tx, projectID)
			if err != nil {
				return err
			}
		}
		result, err = toProject(ctx, tx, rows[0], count)
		return err
	})
	return
}

func projectNeedsCount(ctx context.Context, db queryer, projectID string) (int, error) {
	rows, err := records(ctx, db, `SELECT a.id, a.thread_id, w.thread_id AS joined
	 FROM attentions a LEFT JOIN attention_waiters w ON w.attention_id = a.id
	 WHERE a.project_id = ? AND a.closed = 0`, projectID)
	if err != nil {
		return 0, err
	}
	attentions, asked := map[string]bool{}, map[string]bool{}
	for _, row := range rows {
		attentions[row.text("id")] = true
		asked[row.text("thread_id")] = true
		asked[row.text("joined")] = true
	}
	count := len(attentions)
	// Only stage and aside fields contribute to the badge. Message recency,
	// workspace data, artifacts and todos belong to the full thread view.
	candidates, err := records(ctx, db, needsMeCandidatesQuery(needsMeCandidateColumns, "project_id = ?", ""), projectID, projectID, projectID)
	if err != nil {
		return 0, err
	}
	for _, row := range candidates {
		if asked[row.text("id")] {
			continue
		}
		merged, err := row.json("merged", nil)
		if err != nil {
			return 0, err
		}
		pull, err := row.json("pull_request", nil)
		if err != nil {
			return 0, err
		}
		facts := threadStageFacts(row, asObject(merged), asObject(pull))
		if facts.needsUser(ThreadStage(facts)) || row.present("aside_until") && row.flag("aside_due") {
			count++
		}
	}
	return count, nil
}

func (reader Reader) ListProjects(ctx context.Context) (result []ProjectView, err error) {
	return reader.listProjects(ctx, "", "SELECT * FROM projects ORDER BY updated_at DESC")
}

// ProjectIDs checks membership without computing usage or attention summaries.
func (reader Reader) ProjectIDs(ctx context.Context) (map[string]bool, error) {
	rows, err := records(ctx, reader.DB, "SELECT id FROM projects")
	if err != nil {
		return nil, err
	}
	ids := make(map[string]bool, len(rows))
	for _, row := range rows {
		ids[row.text("id")] = true
	}
	return ids, nil
}

func (reader Reader) ListProjectsByID(ctx context.Context, ids []string) ([]ProjectView, error) {
	values, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	return reader.listProjects(ctx, string(values), "SELECT * FROM projects WHERE id IN (SELECT value FROM json_each(?)) ORDER BY updated_at DESC", string(values))
}

func (reader Reader) listProjects(ctx context.Context, filterIDsJSON, query string, args ...any) (result []ProjectView, err error) {
	result = []ProjectView{}
	err = reader.snapshot(ctx, func(tx *sql.Tx) error {
		rows, err := records(ctx, tx, query, args...)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		var usageRows []record
		const projectUsage = "SELECT project_id, " + projectUsageColumns + " FROM conversations"
		if filterIDsJSON == "" {
			usageRows, err = records(ctx, tx, projectUsage+" GROUP BY project_id")
		} else {
			usageRows, err = records(ctx, tx, projectUsage+" WHERE project_id IN (SELECT value FROM json_each(?)) GROUP BY project_id", filterIDsJSON)
		}
		if err != nil {
			return err
		}
		usageByProject := make(map[string]record, len(usageRows))
		for _, row := range usageRows {
			usageByProject[row.text("project_id")] = row
		}
		var attentionRows []record
		if filterIDsJSON == "" {
			attentionRows, err = records(ctx, tx, `SELECT a.project_id, a.id, a.thread_id, w.thread_id AS joined
			 FROM attentions a LEFT JOIN attention_waiters w ON w.attention_id = a.id
			 WHERE a.closed = 0`)
		} else {
			attentionRows, err = records(ctx, tx, `SELECT a.project_id, a.id, a.thread_id, w.thread_id AS joined
			 FROM attentions a LEFT JOIN attention_waiters w ON w.attention_id = a.id
			 WHERE a.closed = 0 AND a.project_id IN (SELECT value FROM json_each(?))`, filterIDsJSON)
		}
		if err != nil {
			return err
		}
		attentionsByProject := map[string]map[string]bool{}
		askedByProject := map[string]map[string]bool{}
		for _, row := range attentionRows {
			pid := row.text("project_id")
			if attentionsByProject[pid] == nil {
				attentionsByProject[pid] = map[string]bool{}
				askedByProject[pid] = map[string]bool{}
			}
			attentionsByProject[pid][row.text("id")] = true
			if id := row.text("thread_id"); id != "" {
				askedByProject[pid][id] = true
			}
			if id := row.text("joined"); id != "" {
				askedByProject[pid][id] = true
			}
		}
		needsByProject := make(map[string]int, len(rows))
		for pid, atts := range attentionsByProject {
			needsByProject[pid] = len(atts)
		}
		var candidateRows []record
		if filterIDsJSON == "" {
			candidateRows, err = records(ctx, tx, needsMeCandidatesQuery("t.project_id, "+needsMeCandidateColumns, "", ""))
		} else {
			candidateRows, err = records(ctx, tx, needsMeCandidatesQuery("t.project_id, "+needsMeCandidateColumns, "project_id IN (SELECT value FROM json_each(?))", ""), filterIDsJSON, filterIDsJSON, filterIDsJSON)
		}
		if err != nil {
			return err
		}
		for _, row := range candidateRows {
			pid := row.text("project_id")
			if askedByProject[pid][row.text("id")] {
				continue
			}
			merged, err := row.json("merged", nil)
			if err != nil {
				return err
			}
			pull, err := row.json("pull_request", nil)
			if err != nil {
				return err
			}
			facts := threadStageFacts(row, asObject(merged), asObject(pull))
			if facts.needsUser(ThreadStage(facts)) || row.present("aside_until") && row.flag("aside_due") {
				needsByProject[pid]++
			}
		}
		result = make([]ProjectView, 0, len(rows))
		for _, row := range rows {
			pid := row.text("id")
			usageRow := usageByProject[pid]
			if usageRow == nil {
				usageRow = record{}
			}
			view, err := toProjectWithUsage(row, needsByProject[pid], usageRow)
			if err != nil {
				return err
			}
			result = append(result, view)
		}
		return nil
	})
	return
}

const needsMeThreadSummaryColumns = `t.project_id, t.id, t.title, t.started, t.last_report, t.last_headline, t.last_artifacts,
 t.reported_at, t.reported_head, t.merged, t.pull_request, t.check_failures,
 t.stopped_reason, t.stopped_by, t.stopped_at,
 t.reviewed_at, t.reviewer_id, t.review_rounds, t.reviewing,
 t.aside_until, t.aside_reason, t.aside_by, t.aside_due,
 t.review_of, t.autopilot_held, t.updated_at,
 c.turn_id, c.pending_seq, c.last_turn_at, c.last_outcome, c.wait_id`

func toNeedsMeThreadSummary(row record, stage string) NeedsMeThreadSummary {
	summary := NeedsMeThreadSummary{
		ID:            row.text("id"),
		ProjectID:     row.text("project_id"),
		Title:         row.text("title"),
		Stage:         stage,
		LastHeadline:  row["last_headline"],
		LastArtifacts: []any{},
		AutopilotHeld: row["autopilot_held"],
	}
	if row.present("aside_until") {
		summary.Aside = &AsideView{
			Until:  row.integer("aside_until"),
			Reason: row.text("aside_reason"),
			By:     row.text("aside_by"),
			Due:    row.flag("aside_due"),
		}
	}
	if row.present("stopped_reason") {
		by := row.text("stopped_by")
		if !row.present("stopped_by") {
			by = "user"
		}
		summary.Stopped = &StoppedView{
			Reason: row.text("stopped_reason"),
			By:     by,
			At:     row.integer("stopped_at"),
		}
	}
	if row.text("reviewer_id") != "" {
		summary.Review = &ReviewView{
			ReviewerID: row.text("reviewer_id"),
			Rounds:     row.integer("review_rounds"),
			Reviewing:  row.flag("reviewing"),
		}
	}
	return summary
}

func resolveSummaryArtifacts(ctx context.Context, db queryer, summaries map[string]NeedsMeThreadSummary, rawArtifactIDs map[string][]string) error {
	unique := make([]string, 0)
	seen := make(map[string]struct{})
	for _, ids := range rawArtifactIDs {
		for _, id := range ids {
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return nil
	}
	type artifactMeta struct {
		projectID string
		kind      string
		title     string
	}
	byID := make(map[string]artifactMeta, len(unique))
	const chunkSize = 200
	for start := 0; start < len(unique); start += chunkSize {
		end := min(start+chunkSize, len(unique))
		chunk := unique[start:end]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := records(ctx, db, "SELECT id, project_id, kind, title FROM artifacts WHERE id IN ("+inPlaceholders(len(chunk))+")", args...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			byID[row.text("id")] = artifactMeta{
				projectID: row.text("project_id"),
				kind:      row.text("kind"),
				title:     row.text("title"),
			}
		}
	}
	for threadID, ids := range rawArtifactIDs {
		summary, ok := summaries[threadID]
		if !ok {
			continue
		}
		resolved := make([]any, 0, len(ids))
		for _, id := range ids {
			meta, exists := byID[id]
			if !exists || meta.projectID != summary.ProjectID {
				continue
			}
			resolved = append(resolved, object{"id": id, "kind": meta.kind, "title": meta.title})
		}
		summary.LastArtifacts = resolved
		summaries[threadID] = summary
	}
	return nil
}

func needsMeItemSortKey(item AllNeedsMeItem) (kindRank int, id string) {
	if item.Item["kind"] == "attention" {
		if att, ok := item.Item["attention"].(AttentionView); ok {
			return 0, att.ID
		}
		return 0, ""
	}
	threadID, _ := item.Item["threadId"].(string)
	return 1, threadID
}

// ListAllNeedsMe returns every open attention and user-facing thread across all projects
// in a single consistent snapshot, along with lightweight summaries for referenced threads.
func (reader Reader) ListAllNeedsMe(ctx context.Context) (result AllNeedsMeResult, err error) {
	result = AllNeedsMeResult{
		Items:   []AllNeedsMeItem{},
		Threads: map[string]NeedsMeThreadSummary{},
	}
	err = reader.snapshot(ctx, func(tx *sql.Tx) error {
		projectRows, err := records(ctx, tx, "SELECT id, name FROM projects")
		if err != nil {
			return err
		}
		if len(projectRows) == 0 {
			return nil
		}
		projectNames := make(map[string]string, len(projectRows))
		for _, row := range projectRows {
			projectNames[row.text("id")] = row.text("name")
		}

		attRows, err := records(ctx, tx, "SELECT * FROM attentions WHERE closed = 0 ORDER BY created_at DESC, id DESC")
		if err != nil {
			return err
		}
		waitersByAttention := make(map[string][]string, len(attRows))
		if len(attRows) > 0 {
			waiterRows, err := records(ctx, tx, `SELECT w.attention_id, w.thread_id
			 FROM attention_waiters w
			 JOIN attentions a ON a.id = w.attention_id
			 WHERE a.closed = 0
			 ORDER BY w.rowid`)
			if err != nil {
				return err
			}
			for _, waiter := range waiterRows {
				attID := waiter.text("attention_id")
				waitersByAttention[attID] = append(waitersByAttention[attID], waiter.text("thread_id"))
			}
		}

		attentions := make([]AttentionView, 0, len(attRows))
		asked := map[string]bool{}
		attentionThreadIDs := make([]string, 0)
		seenAttThread := map[string]bool{}
		addAttThread := func(id string) {
			if id == "" || seenAttThread[id] {
				return
			}
			seenAttThread[id] = true
			attentionThreadIDs = append(attentionThreadIDs, id)
		}
		for _, row := range attRows {
			pid := row.text("project_id")
			if _, ok := projectNames[pid]; !ok {
				continue
			}
			block, err := row.json("block", nil)
			if err != nil {
				return err
			}
			attID := row.text("id")
			ownerID := row.text("thread_id")
			hasOwner := row.present("thread_id")
			if hasOwner && ownerID != "" {
				asked[ownerID] = true
				addAttThread(ownerID)
			}
			joined := []string{}
			for _, threadID := range waitersByAttention[attID] {
				if !hasOwner || threadID != ownerID {
					joined = append(joined, threadID)
					if threadID != "" {
						asked[threadID] = true
						addAttThread(threadID)
					}
				}
			}
			attentions = append(attentions, AttentionView{
				ID:             attID,
				ProjectID:      pid,
				ThreadID:       row["thread_id"],
				JoinedBy:       joined,
				Block:          block,
				MessageID:      row["message_id"],
				ConversationID: row["conversation_id"],
				CreatedAt:      row.integer("created_at"),
			})
		}

		candidateRows, err := records(ctx, tx, needsMeCandidatesQuery(needsMeThreadSummaryColumns, "", ""))
		if err != nil {
			return err
		}

		summaries := make(map[string]NeedsMeThreadSummary)
		rawArtifactIDs := make(map[string][]string)
		type matchedThread struct {
			id        string
			projectID string
			at        int64
		}
		matchedThreads := make([]matchedThread, 0)

		for _, row := range candidateRows {
			pid := row.text("project_id")
			if _, ok := projectNames[pid]; !ok {
				continue
			}
			id := row.text("id")
			if asked[id] {
				continue
			}
			merged, err := row.json("merged", nil)
			if err != nil {
				return err
			}
			pull, err := row.json("pull_request", nil)
			if err != nil {
				return err
			}
			facts := threadStageFacts(row, asObject(merged), asObject(pull))
			stage := ThreadStage(facts)
			asideDue := row.present("aside_until") && row.flag("aside_due")
			if !facts.needsUser(stage) && !asideDue {
				continue
			}
			summaries[id] = toNeedsMeThreadSummary(row, stage)
			if rawArtifacts, err := row.json("last_artifacts", []any{}); err != nil {
				return err
			} else if list, ok := rawArtifacts.([]any); ok && len(list) > 0 {
				ids := make([]string, 0, len(list))
				for _, rawID := range list {
					if artifactID, ok := rawID.(string); ok && artifactID != "" {
						ids = append(ids, artifactID)
					}
				}
				if len(ids) > 0 {
					rawArtifactIDs[id] = ids
				}
			}
			at := max(row.integer("updated_at"), row.integer("reported_at"), row.integer("last_turn_at"))
			if asideDue {
				at = max(at, row.integer("aside_until"))
			}
			matchedThreads = append(matchedThreads, matchedThread{id: id, projectID: pid, at: at})
		}

		missingAttThreads := make([]string, 0, len(attentionThreadIDs))
		for _, id := range attentionThreadIDs {
			if _, ok := summaries[id]; !ok {
				missingAttThreads = append(missingAttThreads, id)
			}
		}
		const chunkSize = 200
		for start := 0; start < len(missingAttThreads); start += chunkSize {
			end := min(start+chunkSize, len(missingAttThreads))
			chunk := missingAttThreads[start:end]
			args := make([]any, len(chunk))
			for i, id := range chunk {
				args[i] = id
			}
			rows, err := records(ctx, tx, `SELECT `+needsMeThreadSummaryColumns+`, 1 AS open_attentions
			 FROM threads t LEFT JOIN conversations c ON c.id = t.id
			 WHERE t.id IN (`+inPlaceholders(len(chunk))+`)`, args...)
			if err != nil {
				return err
			}
			for _, row := range rows {
				merged, err := row.json("merged", nil)
				if err != nil {
					return err
				}
				pull, err := row.json("pull_request", nil)
				if err != nil {
					return err
				}
				facts := threadStageFacts(row, asObject(merged), asObject(pull))
				summaries[row.text("id")] = toNeedsMeThreadSummary(row, ThreadStage(facts))
			}
		}

		if err := resolveSummaryArtifacts(ctx, tx, summaries, rawArtifactIDs); err != nil {
			return err
		}

		items := make([]AllNeedsMeItem, 0, len(attentions)+len(matchedThreads))
		for _, att := range attentions {
			var threadID any
			if ownerID, ok := att.ThreadID.(string); ok {
				if summary, exists := summaries[ownerID]; exists && summary.ProjectID == att.ProjectID {
					threadID = ownerID
				}
			}
			joinedIDs := []string{}
			for _, id := range att.JoinedBy {
				if summary, exists := summaries[id]; exists && summary.ProjectID == att.ProjectID {
					joinedIDs = append(joinedIDs, id)
				}
			}
			items = append(items, AllNeedsMeItem{
				ProjectID:   att.ProjectID,
				ProjectName: projectNames[att.ProjectID],
				Item:        object{"kind": "attention", "attention": att, "threadId": threadID, "joinedIds": joinedIDs},
				At:          att.CreatedAt,
			})
		}
		for _, matched := range matchedThreads {
			items = append(items, AllNeedsMeItem{
				ProjectID:   matched.projectID,
				ProjectName: projectNames[matched.projectID],
				Item:        object{"kind": "thread", "threadId": matched.id},
				At:          matched.at,
			})
		}

		slices.SortFunc(items, func(a, b AllNeedsMeItem) int {
			if c := cmp.Compare(b.At, a.At); c != 0 {
				return c
			}
			if c := cmp.Compare(a.ProjectID, b.ProjectID); c != 0 {
				return c
			}
			aRank, aID := needsMeItemSortKey(a)
			bRank, bID := needsMeItemSortKey(b)
			if c := cmp.Compare(aRank, bRank); c != 0 {
				return c
			}
			return cmp.Compare(bID, aID)
		})

		result = AllNeedsMeResult{
			Items:   items,
			Threads: summaries,
		}
		return nil
	})
	return
}
