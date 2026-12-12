package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/schema"
)

func TestQueryPlansAvoidEventsScanAndUseProjectIndexes(t *testing.T) {
	t.Parallel()
	repo, err := Open(t.Context(), Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	explain := func(query string, args ...any) []string {
		t.Helper()
		rows, err := repo.Store.DB().QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var details []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			details = append(details, detail)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return details
	}

	threadPlan := strings.Join(explain(threadSelect+" WHERE t.project_id = ? ORDER BY t.id", "prj_a"), "\n")
	if strings.Contains(threadPlan, "SCAN events") {
		t.Fatalf("threadSelect unexpectedly scans events table:\n%s", threadPlan)
	}

	convPlan := strings.Join(explain("SELECT sum(input_tokens), count(turn_id) FROM conversations WHERE project_id = ?", "prj_a"), "\n")
	if !strings.Contains(convPlan, "conversations_project") {
		t.Fatalf("conversations query did not use conversations_project index:\n%s", convPlan)
	}

	changedPlan := strings.Join(explain("SELECT id FROM threads WHERE project_id = ? AND changed_seq > ?", "prj_a", 10), "\n")
	if !strings.Contains(changedPlan, "threads_project_changed") {
		t.Fatalf("incremental threads query did not use threads_project_changed index:\n%s", changedPlan)
	}

	backfillPlan := strings.Join(explain(`UPDATE threads SET workspace_source_id = (
		 SELECT json_extract(e.data, '$.sourceId') FROM events e
		 WHERE e.project_id = threads.project_id
		  AND e.type = 'workspace.opened'
		  AND json_extract(e.data, '$.sourceId') IS NOT NULL
		  AND json_extract(e.data, '$.threadId') = threads.id
		 ORDER BY e.seq DESC LIMIT 1
		) WHERE workspace_source_id IS NULL AND workspace_label IS NOT NULL`), "\n")
	if !strings.Contains(backfillPlan, "events_project") || strings.Contains(backfillPlan, "SCAN events") {
		t.Fatalf("v68 backfill query did not use events_project index:\n%s", backfillPlan)
	}

	searchThreadLookupPlan := strings.Join(explain("SELECT id, title FROM threads WHERE project_id = ? AND id IN (?, ?)", "prj_a", "thr_1", "thr_2"), "\n")
	if strings.Contains(searchThreadLookupPlan, "SCAN threads") || !strings.Contains(searchThreadLookupPlan, "id=?") {
		t.Fatalf("search thread lookup did not seek by id:\n%s", searchThreadLookupPlan)
	}

	searchArtifactLookupPlan := strings.Join(explain("SELECT id, kind FROM artifacts WHERE project_id = ? AND id IN (?, ?)", "prj_a", "art_1", "art_2"), "\n")
	if strings.Contains(searchArtifactLookupPlan, "SCAN artifacts") || !strings.Contains(searchArtifactLookupPlan, "id=?") {
		t.Fatalf("search artifact lookup did not seek by id:\n%s", searchArtifactLookupPlan)
	}

	archiveCandidatePlan := strings.Join(explain(archiveCandidateSelect, "prj_a", 10, 1000, 2000, 3000, 3000, 2500), "\n")
	if strings.Contains(archiveCandidatePlan, "SCAN threads") ||
		strings.Contains(archiveCandidatePlan, "SCAN events") ||
		strings.Contains(archiveCandidatePlan, "SCAN todos") ||
		strings.Contains(archiveCandidatePlan, "TEMP B-TREE") ||
		!strings.Contains(archiveCandidatePlan, "threads_project") {
		t.Fatalf("archive candidate query did not use expected indexes:\n%s", archiveCandidatePlan)
	}

	galleryUpdatedPlan := strings.Join(explain(
		galleryArtifactSelect+" WHERE (a.updated_at < ? OR (a.updated_at = ? AND a.id < ?)) ORDER BY a.updated_at DESC, a.id DESC LIMIT ?",
		1800000000000, 1800000000000, "art_z", 49,
	), "\n")
	if strings.Contains(galleryUpdatedPlan, "TEMP B-TREE") || !strings.Contains(galleryUpdatedPlan, "artifacts_updated") {
		t.Fatalf("gallery updated_desc query did not use artifacts_updated index:\n%s", galleryUpdatedPlan)
	}

	galleryCreatedPlan := strings.Join(explain(
		galleryArtifactSelect+" ORDER BY a.created_at DESC, a.id DESC LIMIT ?",
		49,
	), "\n")
	if strings.Contains(galleryCreatedPlan, "TEMP B-TREE") || !strings.Contains(galleryCreatedPlan, "artifacts_created") {
		t.Fatalf("gallery created_desc query did not use artifacts_created index:\n%s", galleryCreatedPlan)
	}

	assertPulsePlan := func(name, query, wantIndex, tableName string, allowCoveringScan bool, args ...any) {
		t.Helper()
		plan := strings.Join(explain(query, args...), "\n")
		hasTableScan := false
		for _, line := range strings.Split(plan, "\n") {
			if strings.Contains(line, "SCAN "+tableName) {
				if allowCoveringScan && strings.Contains(line, "USING COVERING INDEX "+wantIndex) {
					continue
				}
				hasTableScan = true
			}
		}
		if hasTableScan || strings.Contains(plan, "TEMP B-TREE") || !strings.Contains(plan, wantIndex) {
			t.Fatalf("%s did not use expected index %s (no table SCAN %s / no TEMP B-TREE):\n%s", name, wantIndex, tableName, plan)
		}
	}

	assertPulsePlan("pulseSpansProjectOpenSQL", pulseSpansProjectOpenSQL, "pulse_spans_project", "pulse_spans", false, "prj_a", 2000)
	assertPulsePlan("pulseSpansProjectClosedSQL", pulseSpansProjectClosedSQL, "pulse_spans_project", "pulse_spans", false, "prj_a", 1000, 2000)
	assertPulsePlan("pulseSpansGlobalOpenSQL", pulseSpansGlobalOpenSQL, "pulse_spans_range", "pulse_spans", false, 2000)
	assertPulsePlan("pulseSpansGlobalClosedSQL", pulseSpansGlobalClosedSQL, "pulse_spans_range", "pulse_spans", false, 1000, 2000)
	assertPulsePlan("pulseMarkersProjectSQL", pulseMarkersProjectSQL, "pulse_markers_project_at", "pulse_markers", false, "prj_a", 1000, 2000)
	assertPulsePlan("pulseMarkersGlobalSQL", pulseMarkersGlobalSQL, "pulse_markers_at", "pulse_markers", false, 1000, 2000)
	assertPulsePlan("pulseLastReturnedProjectSQL", pulseLastReturnedProjectSQL, "pulse_markers_returned", "pulse_markers", false, "prj_a")
	assertPulsePlan("pulseLastReturnedGlobalSQL", pulseLastReturnedGlobalSQL, "pulse_markers_returned_at", "pulse_markers", true)
	assertPulsePlan("pulseLatestConversationSpan", "SELECT id, stage, occupies_slot, started_at, ended_at, label FROM pulse_spans WHERE conversation_id = ? ORDER BY id DESC LIMIT 1", "pulse_spans_conversation", "pulse_spans", false, "thr_1")
	assertPulsePlan("pulsePruneSpans", "DELETE FROM pulse_spans WHERE ended_at IS NOT NULL AND ended_at < ?", "pulse_spans_range", "pulse_spans", false, 1000)
	assertPulsePlan("pulsePruneMarkers", "DELETE FROM pulse_markers WHERE at < ?", "pulse_markers_at", "pulse_markers", false, 1000)
	assertPulsePlan("pulseBackfillEventsSQL", pulseBackfillEventsSQL, "events_project", "events", false, "prj_a", 1)
}

func TestSchemaV68MigrationBackfillsWorkspaceSourceIDAndChangedSeq(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "v68.sqlite")
	repo, err := Open(t.Context(), Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Store.Append(t.Context(), []eventstore.NewEvent{
		{Type: "project.created", ProjectID: "prj_a", Data: json.RawMessage(`{"name":"迁移测试","coordinatorId":"crd_a"}`)},
		{Type: "thread.created", ProjectID: "prj_a", Data: json.RawMessage(`{"threadId":"thr_a","title":"任务 A"}`)},
		{Type: "thread.created", ProjectID: "prj_a", Data: json.RawMessage(`{"threadId":"thr_no_ws","title":"无工作区任务"}`)},
		{Type: "workspace.opened", ProjectID: "prj_a", Data: json.RawMessage(`{"threadId":"thr_a","sourceId":"src_primary","label":"repo","branch":"work/a","base":"main"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate an existing v68 database lacking workspace_source_id, changed_seq, and the v69 indexes.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"DROP INDEX IF EXISTS conversations_project",
		"DROP INDEX IF EXISTS threads_project_changed",
		"ALTER TABLE threads DROP COLUMN workspace_source_id",
		"ALTER TABLE threads DROP COLUMN changed_seq",
		"PRAGMA user_version = 68",
	} {
		if _, err := db.ExecContext(t.Context(), stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	migrated, err := Open(t.Context(), Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()

	var version int
	if err := migrated.Store.DB().QueryRowContext(t.Context(), "PRAGMA user_version").Scan(&version); err != nil || version != schema.Version {
		t.Fatalf("user_version = %d, want %d (err=%v)", version, schema.Version, err)
	}
	thread, err := migrated.Reader.GetThread(t.Context(), "thr_a")
	if err != nil {
		t.Fatal(err)
	}
	if thread.Workspace == nil || thread.Workspace.SourceID != "src_primary" {
		t.Fatalf("workspace after migration = %+v", thread.Workspace)
	}
	var changedSeq int64
	if err := migrated.Store.DB().QueryRowContext(t.Context(), "SELECT changed_seq FROM threads WHERE id = 'thr_a'").Scan(&changedSeq); err != nil || changedSeq != 4 {
		t.Fatalf("changed_seq after migration = %d, want 4 (err=%v)", changedSeq, err)
	}
	noWS, err := migrated.Reader.GetThread(t.Context(), "thr_no_ws")
	if err != nil {
		t.Fatal(err)
	}
	if noWS.Workspace != nil {
		t.Fatalf("expected nil workspace for thr_no_ws, got %+v", noWS.Workspace)
	}
}

func TestListProjectsBatchAggregationAndOpenAttentions(t *testing.T) {
	t.Parallel()
	now := int64(1800000000000)
	repo, err := Open(t.Context(), Options{Path: ":memory:", Now: func() time.Time { return time.UnixMilli(now) }})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	if _, err := repo.Store.Append(t.Context(), []eventstore.NewEvent{
		{Type: "project.created", ProjectID: "prj_a", Data: json.RawMessage(`{"name":"项目 A","coordinatorId":"crd_a"}`)},
		{Type: "project.created", ProjectID: "prj_b", Data: json.RawMessage(`{"name":"项目 B","coordinatorId":"crd_b"}`)},
		{Type: "project.created", ProjectID: "prj_c", Data: json.RawMessage(`{"name":"空项目","coordinatorId":"crd_c"}`)},
		{Type: "thread.created", ProjectID: "prj_a", Data: json.RawMessage(`{"threadId":"thr_a1","title":"提问者"}`)},
		{Type: "thread.created", ProjectID: "prj_a", Data: json.RawMessage(`{"threadId":"thr_a2","title":"等待者 1"}`)},
		{Type: "thread.created", ProjectID: "prj_a", Data: json.RawMessage(`{"threadId":"thr_a3","title":"等待者 2"}`)},
		{Type: "thread.created", ProjectID: "prj_a", Data: json.RawMessage(`{"threadId":"thr_a4","title":"待验收"}`)},
		{Type: "thread.started", ProjectID: "prj_a", Data: json.RawMessage(`{"threadId":"thr_a4"}`)},
		{Type: "thread.reported", ProjectID: "prj_a", Data: json.RawMessage(`{"threadId":"thr_a4","report":"ready","headline":"完成","summary":"已检查","artifacts":[]}`)},
		{Type: "attention.opened", ProjectID: "prj_a", Data: json.RawMessage(`{"attentionId":"att_1","threadId":"thr_a1","block":{"type":"confirm","title":"确认 1"}}`)},
		{Type: "attention.joined", ProjectID: "prj_a", Data: json.RawMessage(`{"attentionId":"att_1","threadId":"thr_a1"}`)},
		{Type: "attention.joined", ProjectID: "prj_a", Data: json.RawMessage(`{"attentionId":"att_1","threadId":"thr_a2"}`)},
		{Type: "attention.joined", ProjectID: "prj_a", Data: json.RawMessage(`{"attentionId":"att_1","threadId":"thr_a3"}`)},
		{Type: "attention.opened", ProjectID: "prj_a", Data: json.RawMessage(`{"attentionId":"att_2","threadId":null,"block":{"type":"confirm","title":"确认 2"}}`)},
		{Type: "turn.started", ProjectID: "prj_a", Data: json.RawMessage(`{"conversationId":"thr_a1","turnId":"turn_1","model":"gpt-5"}`)},
		{Type: "turn.step", ProjectID: "prj_a", Data: json.RawMessage(`{"conversationId":"thr_a1","sawSeq":1,"usage":{"input":100,"output":25,"cost":{"currency":"USD","amount":0.12}}}`)},
		{Type: "thread.created", ProjectID: "prj_b", Data: json.RawMessage(`{"threadId":"thr_b1","title":"失败任务"}`)},
		{Type: "turn.started", ProjectID: "prj_b", Data: json.RawMessage(`{"conversationId":"thr_b1","turnId":"turn_b1","model":"gpt-5"}`)},
		{Type: "turn.step", ProjectID: "prj_b", Data: json.RawMessage(`{"conversationId":"thr_b1","sawSeq":1,"usage":{"input":40,"output":10,"cost":{"currency":"CNY","amount":0.5}}}`)},
		{Type: "turn.finished", ProjectID: "prj_b", Data: json.RawMessage(`{"conversationId":"thr_b1","outcome":"failed","error":{"message":"boom"}}`)},
	}); err != nil {
		t.Fatal(err)
	}

	projects, err := repo.Reader.ListProjects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]ProjectView{}
	for _, p := range projects {
		byID[p.ID] = p
	}
	if byID["prj_a"].NeedsMe != 3 || byID["prj_a"].RunningTurns != 1 || byID["prj_a"].Usage["input"] != int64(100) {
		t.Fatalf("prj_a summary mismatch: %+v", byID["prj_a"])
	}
	if byID["prj_b"].NeedsMe != 1 || byID["prj_b"].RunningTurns != 0 || byID["prj_b"].Usage["output"] != int64(10) {
		t.Fatalf("prj_b summary mismatch: %+v", byID["prj_b"])
	}
	if byID["prj_c"].NeedsMe != 0 || byID["prj_c"].RunningTurns != 0 || byID["prj_c"].Usage["input"] != int64(0) {
		t.Fatalf("prj_c summary mismatch: %+v", byID["prj_c"])
	}

	filtered, err := repo.Reader.ListProjectsByID(t.Context(), []string{"prj_a", "prj_c"})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 2 {
		t.Fatalf("filtered projects len = %d, want 2", len(filtered))
	}

	detail, err := repo.Reader.GetProjectDetail(t.Context(), "prj_a")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.NeedsMe) != 3 {
		t.Fatalf("prj_a detail needsMe len = %d, want 3", len(detail.NeedsMe))
	}
	firstAtt := detail.NeedsMe[0]["attention"].(AttentionView)
	if firstAtt.ID != "att_1" || len(firstAtt.JoinedBy) != 2 || firstAtt.JoinedBy[0] != "thr_a2" || firstAtt.JoinedBy[1] != "thr_a3" {
		t.Fatalf("att_1 waiters mismatch: %+v", firstAtt)
	}
	if detail.NeedsMe[0]["threadId"] != "thr_a1" {
		t.Fatalf("att_1 threadId = %v, want thr_a1", detail.NeedsMe[0]["threadId"])
	}
	joinedIDs := detail.NeedsMe[0]["joinedIds"].([]string)
	if len(joinedIDs) != 2 || joinedIDs[0] != "thr_a2" || joinedIDs[1] != "thr_a3" {
		t.Fatalf("att_1 joinedIds = %v", joinedIDs)
	}
}

func TestGetProjectDetailSinceTracksChangedSeqAndSameHourArchive(t *testing.T) {
	t.Parallel()
	const hourMs = int64(time.Hour / time.Millisecond)
	const dayMs = int64(24 * time.Hour / time.Millisecond)
	now := (1800000000000 / hourMs) * hourMs // Exact start of an hour.
	repo, err := Open(t.Context(), Options{Path: ":memory:", Now: func() time.Time { return time.UnixMilli(now) }})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	appendOne := func(eventType string, data string) {
		t.Helper()
		if _, err := repo.Store.Append(t.Context(), []eventstore.NewEvent{{Type: eventType, ProjectID: "prj_a", Data: json.RawMessage(data)}}); err != nil {
			t.Fatal(err)
		}
	}

	appendOne("project.created", `{"name":"增量测试","coordinatorId":"crd_a"}`)
	appendOne("thread.created", `{"threadId":"thr_a","title":"任务 A"}`)
	appendOne("thread.created", `{"threadId":"thr_b","title":"任务 B"}`)
	appendOne("artifact.created", `{"artifactId":"art_1","kind":"document","title":"初版文档","content":"hello","author":"thr_a"}`)
	appendOne("thread.reported", `{"threadId":"thr_a","report":"ready","headline":"交付","summary":"说明","artifacts":["art_1"]}`)
	appendOne("branch.merged", `{"threadId":"thr_b","head":"abc","into":"main"}`)
	appendOne("thread.reported", `{"threadId":"thr_b","report":"done","headline":"已合入","summary":"完成","artifacts":[]}`)

	base, err := repo.Reader.GetProjectDetailSince(t.Context(), "prj_a", 0, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if base.Partial || len(base.Threads) != 2 {
		t.Fatalf("initial delta = %+v", base)
	}

	// Updating todo on thr_b should return only thr_b.
	appendOne("todo.updated", `{"conversationId":"thr_b","items":[{"label":"第一步","status":"doing"}]}`)
	delta, err := repo.Reader.GetProjectDetailSince(t.Context(), "prj_a", base.Seq, base.At, true)
	if err != nil {
		t.Fatal(err)
	}
	if !delta.Partial || len(delta.Threads) != 1 || delta.Threads[0].ID != "thr_b" || delta.Threads[0].Doing != "第一步" {
		t.Fatalf("todo delta mismatch: %+v", delta.Threads)
	}

	// Revising art_1 (referenced in thr_a.last_artifacts) should touch thr_a.
	appendOne("artifact.revised", `{"artifactId":"art_1","title":"新版文档","version":2,"content":"world","author":"user","reason":"update","quotes":{}}`)
	delta2, err := repo.Reader.GetProjectDetailSince(t.Context(), "prj_a", delta.Seq, delta.At, true)
	if err != nil {
		t.Fatal(err)
	}
	if !delta2.Partial || len(delta2.Threads) != 1 || delta2.Threads[0].ID != "thr_a" {
		t.Fatalf("artifact revise delta mismatch: %+v", delta2.Threads)
	}

	// Advance clock to just before 24h after landing (same hour as 24h boundary), then cross 24h within the same hour.
	if _, err := repo.Store.DB().ExecContext(t.Context(), "UPDATE threads SET landed_at = ?, reported_at = ? WHERE id = 'thr_b'", now+1000, now+1000); err != nil {
		t.Fatal(err)
	}
	now = now + dayMs + 500 // 500ms before 24h archive boundary, inside the same hour.
	beforeArchive, err := repo.Reader.GetProjectDetailSince(t.Context(), "prj_a", 0, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	now += 1000 // Crosses landed_at + 24h within the same hour.
	afterArchive, err := repo.Reader.GetProjectDetailSince(t.Context(), "prj_a", beforeArchive.Seq, beforeArchive.At, true)
	if err != nil {
		t.Fatal(err)
	}
	if !afterArchive.Partial || len(afterArchive.Threads) != 1 || afterArchive.Threads[0].ID != "thr_b" || !afterArchive.Threads[0].Archived {
		t.Fatalf("same-hour 24h archive delta mismatch: %+v", afterArchive.Threads)
	}
}

func TestGetProjectDetailSinceCrossHourIncrementalArchive(t *testing.T) {
	t.Parallel()
	const hourMs = int64(time.Hour / time.Millisecond)
	const dayMs = int64(24 * time.Hour / time.Millisecond)
	const weekMs = int64(7 * 24 * time.Hour / time.Millisecond)
	baseTime := (1800000000000 / hourMs) * hourMs // Exact start of an hour.
	now := baseTime - 14*dayMs
	repo, err := Open(t.Context(), Options{Path: ":memory:", Now: func() time.Time { return time.UnixMilli(now) }})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	appendOne := func(eventType, data string) {
		t.Helper()
		if _, err := repo.Store.Append(t.Context(), []eventstore.NewEvent{{
			Type: eventType, ProjectID: "prj_a", Data: json.RawMessage(data),
		}}); err != nil {
			t.Fatal(err)
		}
	}

	// Create an old thread that is already archived well before baseTime.
	appendOne("project.created", `{"name":"跨整点增量测试","coordinatorId":"crd_a"}`)
	appendOne("thread.created", `{"threadId":"thr_old_archived","title":"历史已归档"}`)
	appendOne("thread.reported", `{"threadId":"thr_old_archived","report":"done","headline":"旧完成","summary":"ok","artifacts":[]}`)

	// Move to baseTime and create threads covering active, 24h landed, 7d updated_at, 7d message_at, 7d todo_at, and user-after-landed.
	now = baseTime
	appendOne("thread.created", `{"threadId":"thr_active","title":"进行中"}`)
	appendOne("thread.created", `{"threadId":"thr_landed_24h","title":"合入后 24h 归档"}`)
	appendOne("branch.merged", `{"threadId":"thr_landed_24h","head":"abc","into":"main"}`)
	appendOne("thread.reported", `{"threadId":"thr_landed_24h","report":"done","headline":"已合入","summary":"ok","artifacts":[]}`)

	appendOne("thread.created", `{"threadId":"thr_idle_7d","title":"静置 7d 归档"}`)
	appendOne("thread.reported", `{"threadId":"thr_idle_7d","report":"done","headline":"已完成","summary":"ok","artifacts":[]}`)

	appendOne("thread.created", `{"threadId":"thr_msg_7d","title":"消息续期 7d 归档"}`)
	appendOne("thread.reported", `{"threadId":"thr_msg_7d","report":"done","headline":"已完成","summary":"ok","artifacts":[]}`)

	appendOne("thread.created", `{"threadId":"thr_todo_7d","title":"待办续期 7d 归档"}`)
	appendOne("thread.reported", `{"threadId":"thr_todo_7d","report":"done","headline":"已完成","summary":"ok","artifacts":[]}`)

	// Agent message at +1d extends ActiveAt of thr_msg_7d without updating threads.updated_at.
	now = baseTime + dayMs
	appendOne("message.posted", `{"messageId":"msg_ext","conversationId":"thr_msg_7d","author":"agent","kind":"message","content":"补充说明"}`)

	// Todo update at +2d extends ActiveAt of thr_todo_7d without updating threads.updated_at.
	now = baseTime + 2*dayMs
	appendOne("todo.updated", `{"conversationId":"thr_todo_7d","items":[{"label":"收尾","status":"done"}]}`)

	// Create two landed threads at baseTime + 2d: one archives after 24h, the other gets a follow-up user message + completion so it defers to 7d.
	appendOne("thread.created", `{"threadId":"thr_fresh_24h","title":"新合入 24h 归档"}`)
	appendOne("branch.merged", `{"threadId":"thr_fresh_24h","head":"ghi","into":"main"}`)
	appendOne("thread.reported", `{"threadId":"thr_fresh_24h","report":"done","headline":"已合入","summary":"ok","artifacts":[]}`)

	appendOne("thread.created", `{"threadId":"thr_user_after_landed","title":"合入后用户追问"}`)
	appendOne("branch.merged", `{"threadId":"thr_user_after_landed","head":"def","into":"main"}`)
	appendOne("thread.reported", `{"threadId":"thr_user_after_landed","report":"done","headline":"已合入","summary":"ok","artifacts":[]}`)

	// 30m after landing, user posts a follow-up and marks thread completed -> Stage="done" with user_at > landed_at.
	now = baseTime + 2*dayMs + 30*int64(time.Minute/time.Millisecond)
	appendOne("message.posted", `{"messageId":"msg_user_after","conversationId":"thr_user_after_landed","author":"user","kind":"message","content":"补充一点"}`)
	appendOne("thread.completed", `{"threadId":"thr_user_after_landed"}`)

	// Capture initial full state at baseTime + 2d + 50m (10m before hour boundary).
	now = baseTime + 2*dayMs + 50*int64(time.Minute/time.Millisecond)
	full, err := repo.Reader.GetProjectDetailSince(t.Context(), "prj_a", 0, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if full.Partial {
		t.Fatalf("expected initial full snapshot")
	}

	state := make(map[string]ThreadView, len(full.Threads))
	for _, th := range full.Threads {
		state[th.ID] = th
	}
	cursorSeq, cursorAt := full.Seq, full.At

	stepAndVerify := func(nextNow int64, wantIDs []string, label string) {
		t.Helper()
		now = nextNow
		delta, err := repo.Reader.GetProjectDetailSince(t.Context(), "prj_a", cursorSeq, cursorAt, true)
		if err != nil {
			t.Fatalf("%s: GetProjectDetailSince error: %v", label, err)
		}
		if !delta.Partial {
			t.Fatalf("%s: expected Partial=true across hour boundary, got full rebuild (threads=%d)", label, len(delta.Threads))
		}
		gotIDs := make([]string, 0, len(delta.Threads))
		for _, th := range delta.Threads {
			gotIDs = append(gotIDs, th.ID)
			state[th.ID] = th
		}
		if len(wantIDs) == 0 && len(gotIDs) == 0 {
			// match
		} else if !reflect.DeepEqual(gotIDs, wantIDs) {
			t.Fatalf("%s: delta thread IDs = %v, want %v", label, gotIDs, wantIDs)
		}
		// Verify applying delta onto previous state matches a fresh full GetProjectDetail 100%.
		fresh, err := repo.Reader.GetProjectDetail(t.Context(), "prj_a")
		if err != nil {
			t.Fatalf("%s: GetProjectDetail error: %v", label, err)
		}
		if len(fresh.Threads) != len(state) {
			t.Fatalf("%s: thread count mismatch %d vs %d", label, len(state), len(fresh.Threads))
		}
		for _, expected := range fresh.Threads {
			if !reflect.DeepEqual(state[expected.ID], expected) {
				t.Fatalf("%s: patched thread %s mismatch:\ngot:  %+v\nwant: %+v", label, expected.ID, state[expected.ID], expected)
			}
		}
		cursorSeq, cursorAt = delta.Seq, delta.At
	}

	// 1. Cross hour boundary (+20m -> +3h10m) with no thread crossing 24h/7d archive window.
	stepAndVerify(baseTime+2*dayMs+3*hourMs+10*int64(time.Minute/time.Millisecond), nil, "cross-hour no archive")

	// 2. Cross 24h boundary for thr_fresh_24h (landed at baseTime + 2d) across an hour boundary -> only thr_fresh_24h.
	//    thr_user_after_landed also crossed 24h since landed_at, but user_at > landed_at prevents 24h archival and must not appear in delta.
	stepAndVerify(baseTime+3*dayMs+2*hourMs, []string{"thr_fresh_24h"}, "cross-hour 24h landed archive")

	// 3. Advance to baseTime + 7d - 10m (just before 7d boundary of thr_idle_7d) -> no archival yet.
	stepAndVerify(baseTime+weekMs-10*int64(time.Minute/time.Millisecond), nil, "before 7d idle archive")

	// 4. Cross hour/day boundary to baseTime + 7d + 10m -> only thr_idle_7d transitions to Archived=true.
	//    thr_msg_7d (ActiveAt=+1d), thr_todo_7d (ActiveAt=+2d), thr_user_after_landed (ActiveAt=+2d30m) must NOT archive yet.
	stepAndVerify(baseTime+weekMs+10*int64(time.Minute/time.Millisecond), []string{"thr_idle_7d"}, "cross-hour 7d updated_at archive")

	// 5. Cross baseTime + 8d + 10m -> thr_msg_7d transitions via 7d message_at (despite updated_at == baseTime).
	stepAndVerify(baseTime+weekMs+dayMs+10*int64(time.Minute/time.Millisecond), []string{"thr_msg_7d"}, "cross-hour 7d message_at archive")

	// 6. Cross baseTime + 9d + 10m -> thr_todo_7d transitions via 7d todo_at (despite updated_at == baseTime).
	stepAndVerify(baseTime+weekMs+2*dayMs+10*int64(time.Minute/time.Millisecond), []string{"thr_todo_7d"}, "cross-hour 7d todo_at archive")

	// 7. Cross baseTime + 9d + 40m -> thr_user_after_landed transitions via 7d ActiveAt (+2d30m + 7d).
	stepAndVerify(baseTime+weekMs+2*dayMs+40*int64(time.Minute/time.Millisecond), []string{"thr_user_after_landed"}, "cross-hour 7d user-after-landed archive")

	// 8. Further cross-hour/day jumps produce empty partial deltas (already-archived threads are never resent).
	stepAndVerify(baseTime+weekMs+10*dayMs, nil, "post-archive quiet cross-day")

	// 9. Clock moving backward or sinceAt == 0 falls back safely to full snapshot (Partial=false).
	now = cursorAt - hourMs
	backwards, err := repo.Reader.GetProjectDetailSince(t.Context(), "prj_a", cursorSeq, cursorAt, true)
	if err != nil {
		t.Fatal(err)
	}
	if backwards.Partial || len(backwards.Threads) != len(state) {
		t.Fatalf("backward clock should fall back to full snapshot: partial=%v len=%d", backwards.Partial, len(backwards.Threads))
	}
	zeroAt, err := repo.Reader.GetProjectDetailSince(t.Context(), "prj_a", cursorSeq, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if zeroAt.Partial || len(zeroAt.Threads) != len(state) {
		t.Fatalf("sinceAt==0 should fall back to full snapshot: partial=%v len=%d", zeroAt.Partial, len(zeroAt.Threads))
	}
}

func TestSearchOnDemandMetadataLookupAndSQLitePragmas(t *testing.T) {
	t.Parallel()
	repo, err := Open(t.Context(), Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	var cacheSize, tempStore int
	if err := repo.Store.DB().QueryRowContext(t.Context(), "PRAGMA cache_size").Scan(&cacheSize); err != nil {
		t.Fatal(err)
	}
	if cacheSize != -32000 {
		t.Fatalf("PRAGMA cache_size = %d, want -32000", cacheSize)
	}
	if err := repo.Store.DB().QueryRowContext(t.Context(), "PRAGMA temp_store").Scan(&tempStore); err != nil {
		t.Fatal(err)
	}
	if tempStore != 2 {
		t.Fatalf("PRAGMA temp_store = %d, want 2 (MEMORY)", tempStore)
	}

	events := []eventstore.NewEvent{
		{Type: "project.created", ProjectID: "prj_a", Data: json.RawMessage(`{"name":"搜索项目","coordinatorId":"crd_a"}`)},
		{Type: "project.created", ProjectID: "prj_b", Data: json.RawMessage(`{"name":"其他项目","coordinatorId":"crd_b"}`)},
		{Type: "thread.created", ProjectID: "prj_a", Data: json.RawMessage(`{"threadId":"thr_hit","title":"性能优化排查"}`)},
		{Type: "thread.created", ProjectID: "prj_a", Data: json.RawMessage(`{"threadId":"thr_empty_title","title":""}`)},
		{Type: "thread.created", ProjectID: "prj_b", Data: json.RawMessage(`{"threadId":"thr_other","title":"跨项目性能优化"}`)},
		{Type: "artifact.created", ProjectID: "prj_a", Data: json.RawMessage(`{"artifactId":"art_board","kind":"whiteboard","title":"架构白板","content":"{\"nodes\":[{\"data\":{\"text\":\"needle_token 白板节点\"}}]}","author":"thr_hit"}`)},
		{Type: "artifact.created", ProjectID: "prj_a", Data: json.RawMessage(`{"artifactId":"art_doc","kind":"document","title":"needle_token 文档","content":"普通文档正文","author":"thr_hit"}`)},
		{Type: "message.posted", ProjectID: "prj_a", Data: json.RawMessage(`{"messageId":"msg_coord","conversationId":"crd_a","author":"user","kind":"message","content":"协调器里的 needle_token 消息"}`)},
		{Type: "message.posted", ProjectID: "prj_a", Data: json.RawMessage(`{"messageId":"msg_thr_1","conversationId":"thr_hit","author":"user","kind":"message","content":"线程第一条 needle_token 消息"}`)},
		{Type: "message.posted", ProjectID: "prj_a", Data: json.RawMessage(`{"messageId":"msg_thr_2","conversationId":"thr_hit","author":"agent","kind":"message","content":"线程第二条 needle_token 消息"}`)},
		{Type: "message.posted", ProjectID: "prj_a", Data: json.RawMessage(`{"messageId":"msg_empty_title","conversationId":"thr_empty_title","author":"user","kind":"message","content":"空标题线程 needle_token 消息"}`)},
		{Type: "message.posted", ProjectID: "prj_b", Data: json.RawMessage(`{"messageId":"msg_other","conversationId":"thr_other","author":"user","kind":"message","content":"其他项目 needle_token 消息"}`)},
	}
	for i := 0; i < 60; i++ {
		id := strings.ReplaceAll(time.Unix(0, int64(i+1)).UTC().Format("150405.000000000"), ".", "")
		events = append(events,
			eventstore.NewEvent{Type: "thread.created", ProjectID: "prj_a", Data: json.RawMessage(`{"threadId":"thr_noise_` + id + `","title":"无关讨论串"}`)},
			eventstore.NewEvent{Type: "artifact.created", ProjectID: "prj_a", Data: json.RawMessage(`{"artifactId":"art_noise_` + id + `","kind":"document","title":"无关产物","content":"无关正文","author":"user"}`)},
		)
	}
	if _, err := repo.Store.Append(t.Context(), events); err != nil {
		t.Fatal(err)
	}

	// Empty query should return empty lists without failing.
	emptyRes, err := repo.Reader.Search(t.Context(), "prj_a", "   ")
	if err != nil {
		t.Fatal(err)
	}
	if len(emptyRes["threads"].([]object)) != 0 || len(emptyRes["artifacts"].([]object)) != 0 || len(emptyRes["messages"].([]object)) != 0 {
		t.Fatalf("empty query returned hits: %+v", emptyRes)
	}

	res, err := repo.Reader.Search(t.Context(), "prj_a", "needle_token")
	if err != nil {
		t.Fatal(err)
	}
	artifacts := res["artifacts"].([]object)
	if len(artifacts) != 2 {
		t.Fatalf("artifacts len = %d, want 2: %+v", len(artifacts), artifacts)
	}
	artifactKinds := map[string]any{}
	for _, hit := range artifacts {
		artifactKinds[hit["id"].(string)] = hit["artifactKind"]
	}
	if artifactKinds["art_board"] != "whiteboard" || artifactKinds["art_doc"] != "document" {
		t.Fatalf("artifact kinds mismatch: %+v", artifactKinds)
	}

	messages := res["messages"].([]object)
	if len(messages) != 4 {
		t.Fatalf("messages len = %d, want 4: %+v", len(messages), messages)
	}
	whereByMsg := map[string]any{}
	for _, hit := range messages {
		whereByMsg[hit["id"].(string)] = hit["where"]
	}
	if whereByMsg["msg_coord"] != nil {
		t.Fatalf("coordinator message where = %#v, want nil", whereByMsg["msg_coord"])
	}
	if whereByMsg["msg_thr_1"] != "性能优化排查" || whereByMsg["msg_thr_2"] != "性能优化排查" {
		t.Fatalf("thread message where mismatch: %+v", whereByMsg)
	}
	if title, ok := whereByMsg["msg_empty_title"].(string); !ok || title != "" {
		t.Fatalf("empty-title thread message where = %#v, want empty string", whereByMsg["msg_empty_title"])
	}

	// Thread-only query should not fail when artifact/message hits are empty.
	threadOnly, err := repo.Reader.Search(t.Context(), "prj_a", "性能优化排查")
	if err != nil {
		t.Fatal(err)
	}
	if len(threadOnly["threads"].([]object)) != 1 || len(threadOnly["artifacts"].([]object)) != 0 || len(threadOnly["messages"].([]object)) != 0 {
		t.Fatalf("thread-only query mismatch: %+v", threadOnly)
	}

	// Missing artifact metadata row should still fall back to "document".
	if _, err := repo.Store.DB().ExecContext(t.Context(), "DELETE FROM artifacts WHERE id = 'art_board'"); err != nil {
		t.Fatal(err)
	}
	fallbackRes, err := repo.Reader.Search(t.Context(), "prj_a", "needle_token")
	if err != nil {
		t.Fatal(err)
	}
	for _, hit := range fallbackRes["artifacts"].([]object) {
		if hit["id"] == "art_board" && hit["artifactKind"] != "document" {
			t.Fatalf("missing artifact row fallback kind = %v, want document", hit["artifactKind"])
		}
	}

	// Verify on-demand lookup helpers skip SQL when empty and only fetch requested IDs via id IN (...).
	spy := &recordingQueryer{inner: repo.Store.DB()}
	if titles, err := lookupThreadTitles(t.Context(), spy, "prj_a", nil); err != nil || len(titles) != 0 {
		t.Fatalf("empty lookupThreadTitles = %v, %v", titles, err)
	}
	if kinds, err := lookupArtifactKinds(t.Context(), spy, "prj_a", nil); err != nil || len(kinds) != 0 {
		t.Fatalf("empty lookupArtifactKinds = %v, %v", kinds, err)
	}
	if len(spy.queries) != 0 {
		t.Fatalf("empty lookups unexpectedly executed queries: %v", spy.queries)
	}
	titles, err := lookupThreadTitles(t.Context(), spy, "prj_a", []string{"thr_hit", "thr_empty_title"})
	if err != nil || len(titles) != 2 {
		t.Fatalf("lookupThreadTitles = %v, %v", titles, err)
	}
	kinds, err := lookupArtifactKinds(t.Context(), spy, "prj_a", []string{"art_doc"})
	if err != nil || len(kinds) != 1 || kinds["art_doc"] != "document" {
		t.Fatalf("lookupArtifactKinds = %v, %v", kinds, err)
	}
	if len(spy.queries) != 2 || !strings.Contains(spy.queries[0], "id IN (?,?)") || !strings.Contains(spy.queries[1], "id IN (?)") {
		t.Fatalf("unexpected lookup queries: %v", spy.queries)
	}
}

type recordingQueryer struct {
	inner   queryer
	queries []string
}

func (r *recordingQueryer) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	r.queries = append(r.queries, query)
	return r.inner.QueryContext(ctx, query, args...)
}

func TestSchemaV75MigrationBackfillsGalleryMetadataAndSearch(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "v75.sqlite")
	repo, err := Open(t.Context(), Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	prj, err := repo.CreateProject(t.Context(), new("旧版项目"), ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	boardJSON := `{"version":1,"nodes":[{"id":"grp","type":"group","x":0,"y":0,"width":500,"height":400,"data":{"title":"决策组","mode":"choose","round":1}},{"id":"p1","type":"prototype","x":20,"y":60,"width":460,"height":320,"data":{"title":"旧版交互原型","note":"历史迁移校验关键词","html":"<div>v75</div>","preview":"/api/files/fil_v75_cover"}}],"edges":[]}`
	art, err := repo.CreateArtifact(t.Context(), prj.ID, NewArtifact{
		Kind:    "whiteboard",
		Title:   "迁移原型白板",
		Author:  prj.CoordinatorID,
		Content: boardJSON,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate an existing v75 database (with Pulse tables) lacking v76 gallery columns, indexes, enhanced preview, and title/note search indexing.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"DROP INDEX IF EXISTS artifacts_updated",
		"DROP INDEX IF EXISTS artifacts_created",
		"ALTER TABLE artifacts DROP COLUMN has_prototype",
		"ALTER TABLE artifacts DROP COLUMN pending_actions",
		`UPDATE artifacts SET preview = '{"kind":"whiteboard","items":2,"connectors":0,"texts":[]}' WHERE id = '` + art.ID + `'`,
		`UPDATE search_text SET body = '' WHERE rowid = (SELECT id FROM search_docs WHERE kind = 'artifact' AND ref_id = '` + art.ID + `')`,
		"PRAGMA user_version = 75",
	} {
		if _, err := db.ExecContext(t.Context(), stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	migrated, err := Open(t.Context(), Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()

	var version int
	if err := migrated.Store.DB().QueryRowContext(t.Context(), "PRAGMA user_version").Scan(&version); err != nil || version != schema.Version {
		t.Fatalf("user_version = %d, want %d (err=%v)", version, schema.Version, err)
	}
	page, err := migrated.Reader.ListGalleryArtifacts(t.Context(), GalleryArtifactsQuery{
		OnlyPrototypes: true,
		Status:         "needs_me",
		Query:          "历史迁移校验关键词",
		IncludeCounts:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Artifact.ID != art.ID {
		t.Fatalf("migrated gallery query = %+v, want %s", page.Items, art.ID)
	}
	prev := asObject(page.Items[0].Artifact.Preview)
	if prev.str("previewImage") != "/api/files/fil_v75_cover" {
		t.Fatalf("migrated previewImage = %q", prev.str("previewImage"))
	}
}

func explainPlanDetails(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := records(t.Context(), db, "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN failed for %q: %v", query, err)
	}
	parts := make([]string, 0, len(rows))
	for _, row := range rows {
		parts = append(parts, row.text("detail"))
	}
	return strings.Join(parts, " | ")
}

func TestSchemaV77QueryPlans(t *testing.T) {
	t.Parallel()
	repo, err := Open(t.Context(), Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	db := repo.Store.DB()

	checks := []struct {
		name      string
		query     string
		args      []any
		wantAll   []string
		forbidAny []string
	}{
		{
			name:      "statusbar turn.step hydration uses events_project_type_conv_seq without temp sort",
			query:     `SELECT data, at FROM events WHERE project_id = ? AND type = 'turn.step' AND json_extract(data, '$.conversationId') = ? ORDER BY seq DESC LIMIT 10`,
			args:      []any{"prj_a", "thr_a"},
			wantAll:   []string{"events_project_type_conv_seq"},
			forbidAny: []string{"TEMP B-TREE"},
		},
		{
			name:      "trace LastStepBefore uses events_project_type_conv_seq",
			query:     `SELECT * FROM events WHERE project_id = ? AND type = 'turn.step' AND json_extract(data, '$.conversationId') = ? AND seq < ? ORDER BY seq DESC LIMIT 1`,
			args:      []any{"prj_a", "thr_a", int64(999)},
			wantAll:   []string{"events_project_type_conv_seq"},
			forbidAny: []string{"TEMP B-TREE"},
		},
		{
			name:      "trace ResearchSteps uses events_research_steps",
			query:     `SELECT * FROM events WHERE project_id = ? AND type = 'research.step' AND json_extract(data, '$.conversationId') = ? AND json_extract(data, '$.toolCallId') = ? AND seq <= ? ORDER BY seq`,
			args:      []any{"prj_a", "thr_a", "call_1", int64(999)},
			wantAll:   []string{"events_research_steps"},
			forbidAny: []string{"TEMP B-TREE"},
		},
		{
			name:      "trace ListTurnEvents uses events_project_conv_seq",
			query:     "SELECT * FROM events WHERE project_id = ? AND seq >= ? AND seq < ? AND type IN (" + traceEventTypes + ") AND json_extract(data, '$.conversationId') = ? ORDER BY seq",
			args:      []any{"prj_a", int64(1), int64(999), "thr_a"},
			wantAll:   []string{"events_project_conv_seq"},
			forbidAny: []string{"TEMP B-TREE"},
		},
		{
			name:    "feedback_withdrawn rollback uses events_project_conv_seq",
			query:   `SELECT coalesce(max(seq), 0) AS seq FROM events WHERE project_id = ? AND json_extract(data, '$.conversationId') = ? AND seq >= ? AND seq < ? AND (type = 'turn.requested' OR (type = 'turn.finished' AND json_extract(data, '$.outcome') IN ('interrupted', 'suspended')))`,
			args:    []any{"prj_a", "thr_a", int64(1), int64(100)},
			wantAll: []string{"events_project_conv_seq"},
		},
		{
			name:      "ListPendingConversations uses conversations_pending without temp sort",
			query:     `SELECT c.* FROM conversations c LEFT JOIN threads t ON t.id = c.id WHERE c.pending_seq > 0 AND c.turn_id IS NULL AND t.stopped_reason IS NULL ORDER BY c.pending_since, c.id`,
			wantAll:   []string{"conversations_pending"},
			forbidAny: []string{"TEMP B-TREE", "SCAN t"},
		},
		{
			name:    "ListRunningConversations uses conversations_running",
			query:   `SELECT * FROM conversations WHERE turn_id IS NOT NULL`,
			wantAll: []string{"conversations_running"},
		},
		{
			name:      "needsMe single-project uses partial covering indexes",
			query:     needsMeCandidatesQuery(needsMeCandidateColumns, "project_id = ?", "t.id"),
			args:      []any{"prj_a", "prj_a", "prj_a"},
			wantAll:   []string{"threads_ready_review", "threads_aside_due", "conversations_needs_me"},
			forbidAny: []string{"SCAN threads\n"},
		},
		{
			name:    "needsMe filtered-projects uses partial covering indexes",
			query:   needsMeCandidatesQuery("t.project_id, "+needsMeCandidateColumns, "project_id IN (SELECT value FROM json_each(?))", ""),
			args:    []any{`["prj_a"]`, `["prj_a"]`, `["prj_a"]`},
			wantAll: []string{"threads_ready_review", "threads_aside_due", "conversations_needs_me"},
		},
		{
			name:    "needsMe global uses partial covering indexes",
			query:   needsMeCandidatesQuery(needsMeThreadSummaryColumns, "", ""),
			wantAll: []string{"threads_ready_review", "threads_aside_due", "conversations_needs_me"},
		},
		{
			name:      "ListAllNeedsMe open attentions uses attentions_open without temp sort",
			query:     `SELECT a.id FROM attentions a WHERE a.closed = 0 ORDER BY a.created_at DESC, a.id DESC`,
			wantAll:   []string{"attentions_open"},
			forbidAny: []string{"TEMP B-TREE"},
		},
		{
			name:      "gallery project updated_desc uses artifacts_project_updated without correlated feedback subquery",
			query:     galleryArtifactSelect + ` WHERE a.project_id = ? AND a.pending_feedback > 0 ORDER BY a.updated_at DESC, a.id DESC LIMIT 49`,
			args:      []any{"prj_a"},
			wantAll:   []string{"artifacts_project_updated"},
			forbidAny: []string{"TEMP B-TREE", "artifact_feedback"},
		},
		{
			name:      "gallery project created_desc uses artifacts_project_created",
			query:     galleryArtifactSelect + ` WHERE a.project_id = ? ORDER BY a.created_at DESC, a.id DESC LIMIT 49`,
			args:      []any{"prj_a"},
			wantAll:   []string{"artifacts_project_created"},
			forbidAny: []string{"TEMP B-TREE"},
		},
		{
			name:      "gallery title_asc uses artifacts_title",
			query:     galleryArtifactSelect + ` ORDER BY lower(a.title) ASC, a.id ASC LIMIT 49`,
			wantAll:   []string{"artifacts_title"},
			forbidAny: []string{"TEMP B-TREE"},
		},
		{
			name:      "DueAsideThreads uses threads_aside_pending",
			query:     `SELECT id, aside_until FROM threads WHERE aside_until IS NOT NULL AND aside_due = 0 ORDER BY aside_until`,
			wantAll:   []string{"threads_aside_pending"},
			forbidAny: []string{"TEMP B-TREE"},
		},
		{
			name:      "rechecking user input uses indexed ranges for transcript wakes and manual requests",
			query:     "SELECT " + pendingUserFromSQL("conversations.pending_since") + " FROM conversations WHERE id = ?",
			args:      []any{"thr_a"},
			wantAll:   []string{"transcript_wake_seq", "events_project_type_conv_seq"},
			forbidAny: []string{"SCAN t", "SCAN e"},
		},
		{
			name:      "PendingIsUserMessage uses conversations PK only",
			query:     `SELECT 1 FROM conversations WHERE id = ? AND pending_seq > 0 AND pending_is_user != 0`,
			args:      []any{"thr_a"},
			forbidAny: []string{"transcript", "events", "SCAN"},
		},
		{
			name:      "LastHandledSeq uses conversations PK only",
			query:     `SELECT last_handled_seq FROM conversations WHERE id = ?`,
			args:      []any{"thr_a"},
			forbidAny: []string{"transcript", "SCAN"},
		},
	}

	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			plan := explainPlanDetails(t, db, tc.query, tc.args...)
			for _, want := range tc.wantAll {
				if !strings.Contains(plan, want) {
					t.Errorf("plan %q missing %q", plan, want)
				}
			}
			for _, forbid := range tc.forbidAny {
				if strings.Contains(plan, forbid) {
					t.Errorf("plan %q unexpectedly contains %q", plan, forbid)
				}
			}
		})
	}
}

func TestSchemaV76ToV77MigrationBackfillsProjections(t *testing.T) {
	t.Parallel()
	now := int64(1800000000000)
	path := filepath.Join(t.TempDir(), "v76.sqlite")
	repo, err := Open(t.Context(), Options{Path: path, Now: func() time.Time { return time.UnixMilli(now) }})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	appendOne := func(eventType, data string) int64 {
		t.Helper()
		now += 100
		evs, err := repo.Store.Append(ctx, []eventstore.NewEvent{{
			Type: eventType, ProjectID: "prj_m", Data: json.RawMessage(data),
		}})
		if err != nil {
			t.Fatal(err)
		}
		return evs[0].Seq
	}

	appendOne("project.created", `{"name":"迁移验证","coordinatorId":"crd_m"}`)
	// Thread 1: unreported completed turn + pending user message + step sawSeq=42
	appendOne("thread.created", `{"threadId":"thr_unreported","title":"未汇报线程"}`)
	appendOne("turn.started", `{"conversationId":"thr_unreported","turnId":"trn_1","model":"m"}`)
	appendOne("turn.step", `{"conversationId":"thr_unreported","turnId":"trn_1","text":"hi","sawSeq":42,"finish":"stop","input":{},"usage":{}}`)
	appendOne("turn.finished", `{"conversationId":"thr_unreported","turnId":"trn_1","outcome":"completed"}`)
	appendOne("message.posted", `{"conversationId":"thr_unreported","messageId":"msg_u1","author":"user","kind":"chat","content":"用户问题"}`)

	// Thread 2: completed and reported ready -> unreported = 0, ready review candidate
	appendOne("thread.created", `{"threadId":"thr_ready","title":"待审线程"}`)
	appendOne("turn.started", `{"conversationId":"thr_ready","turnId":"trn_2","model":"m"}`)
	appendOne("turn.finished", `{"conversationId":"thr_ready","turnId":"trn_2","outcome":"completed"}`)
	appendOne("thread.reported", `{"threadId":"thr_ready","report":"ready","headline":"已完成","summary":"ok","artifacts":[]}`)

	// Thread 3: non-user pending wake (thread.nudged)
	appendOne("thread.created", `{"threadId":"thr_nudge","title":"系统提醒"}`)
	appendOne("thread.nudged", `{"threadId":"thr_nudge"}`)

	// Thread 4: turn.requested -> pending_is_user = 1
	appendOne("thread.created", `{"threadId":"thr_req","title":"请求执行"}`)
	appendOne("turn.requested", `{"conversationId":"thr_req"}`)

	// Artifact with 1 open feedback, 1 finished feedback, 1 withdrawn feedback
	appendOne("artifact.created", `{"artifactId":"art_fb","kind":"document","title":"反馈文档","content":"# hello","author":"crd_m"}`)
	appendOne("artifact.feedback", `{"artifactId":"art_fb","round":1,"version":1,"notify":"crd_m","items":[],"images":[]}`)
	appendOne("artifact.feedback_done", `{"artifactId":"art_fb","round":1,"by":"crd_m","summary":"done"}`)
	appendOne("artifact.feedback", `{"artifactId":"art_fb","round":2,"version":1,"notify":"crd_m","items":[],"images":[]}`)
	appendOne("artifact.feedback", `{"artifactId":"art_fb","round":3,"version":1,"notify":"crd_m","items":[],"images":[]}`)
	appendOne("artifact.feedback_withdrawn", `{"artifactId":"art_fb","round":3,"notify":"crd_m","eventSeq":0}`)

	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate a v76 database without v77 columns, search_dirty, or v77 indexes.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"DROP TABLE IF EXISTS search_dirty",
		"DROP INDEX IF EXISTS conversations_needs_me",
		"DROP INDEX IF EXISTS conversations_pending",
		"DROP INDEX IF EXISTS conversations_running",
		"DROP INDEX IF EXISTS threads_ready_review",
		"DROP INDEX IF EXISTS threads_aside_due",
		"DROP INDEX IF EXISTS threads_aside_pending",
		"DROP INDEX IF EXISTS attentions_open",
		"DROP INDEX IF EXISTS artifacts_project_updated",
		"DROP INDEX IF EXISTS artifacts_project_created",
		"DROP INDEX IF EXISTS artifacts_title",
		"ALTER TABLE artifacts DROP COLUMN pending_feedback",
		"ALTER TABLE conversations DROP COLUMN pending_is_user",
		"ALTER TABLE conversations DROP COLUMN last_handled_seq",
		"ALTER TABLE conversations DROP COLUMN unreported",
		"PRAGMA user_version = 76",
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	migrated, err := Open(ctx, Options{Path: path, Now: func() time.Time { return time.UnixMilli(now) }})
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()

	var version int
	if err := migrated.Store.DB().QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != schema.Version {
		t.Fatalf("user_version = %d, want %d (err=%v)", version, schema.Version, err)
	}

	if got, err := migrated.LastHandledSeq(ctx, "thr_unreported"); err != nil || got != 42 {
		t.Fatalf("LastHandledSeq(thr_unreported) = %d, err = %v; want 42", got, err)
	}
	if got, err := migrated.PendingIsUserMessage(ctx, "thr_unreported"); err != nil || !got {
		t.Fatalf("PendingIsUserMessage(thr_unreported) = %v, err = %v; want true", got, err)
	}
	if got, err := migrated.PendingIsUserMessage(ctx, "thr_nudge"); err != nil || got {
		t.Fatalf("PendingIsUserMessage(thr_nudge) = %v, err = %v; want false", got, err)
	}
	if got, err := migrated.PendingIsUserMessage(ctx, "thr_req"); err != nil || !got {
		t.Fatalf("PendingIsUserMessage(thr_req) = %v, err = %v; want true", got, err)
	}

	pending, err := migrated.ListPendingConversations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pendingUser := map[string]bool{}
	for _, conv := range pending {
		pendingUser[conv.ID] = conv.PendingIsUser
	}
	if !pendingUser["thr_unreported"] || pendingUser["thr_nudge"] || !pendingUser["thr_req"] {
		t.Fatalf("ListPendingConversations PendingIsUser map = %+v", pendingUser)
	}

	page, err := migrated.ListGalleryArtifacts(ctx, GalleryArtifactsQuery{
		ProjectID:     "prj_m",
		Status:        "feedback_pending",
		IncludeCounts: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].PendingFeedback != 1 || page.Counts == nil || page.Counts.FeedbackPending != 1 {
		t.Fatalf("migrated gallery pending feedback = %+v, counts = %+v", page.Items, page.Counts)
	}

	projects, err := migrated.ListProjects(ctx)
	if err != nil || len(projects) != 1 || projects[0].NeedsMe != 1 {
		t.Fatalf("migrated projects = %+v, err = %v; want NeedsMe=1 (thr_ready)", projects, err)
	}
}

func TestSchemaV78RestoresPriorityOfEarlierPendingInput(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "pending.sqlite")
	repo, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	if _, err := repo.Store.Append(ctx, []eventstore.NewEvent{
		{ProjectID: "p", Type: "project.created", Data: json.RawMessage(`{"name":"P","coordinatorId":"c"}`)},
		{ProjectID: "p", Type: "thread.created", Data: json.RawMessage(`{"threadId":"user","title":"User"}`)},
		{ProjectID: "p", Type: "thread.created", Data: json.RawMessage(`{"threadId":"retry","title":"Retry"}`)},
		{ProjectID: "p", Type: "thread.created", Data: json.RawMessage(`{"threadId":"system","title":"System"}`)},
		{ProjectID: "p", Type: "thread.nudged", Data: json.RawMessage(`{"threadId":"system"}`)},
		{ProjectID: "p", Type: "message.posted", Data: json.RawMessage(`{"conversationId":"user","messageId":"m","author":"user","kind":"chat","content":"Hello"}`)},
		{ProjectID: "p", Type: "turn.requested", Data: json.RawMessage(`{"conversationId":"retry"}`)},
		{ProjectID: "p", Type: "thread.nudged", Data: json.RawMessage(`{"threadId":"user"}`)},
		{ProjectID: "p", Type: "thread.nudged", Data: json.RawMessage(`{"threadId":"retry"}`)},
		{ProjectID: "p", Type: "thread.nudged", Data: json.RawMessage(`{"threadId":"system"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	// v78 classified each conversation by its last wake alone.
	if _, err := repo.DB.ExecContext(ctx, "UPDATE conversations SET pending_is_user = 0; PRAGMA user_version = 78"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	migrated, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	for id, want := range map[string]bool{"user": true, "retry": true, "system": false} {
		if got, err := migrated.PendingIsUserMessage(ctx, id); err != nil || got != want {
			t.Errorf("%s priority = %v, want %v, err=%v", id, got, want, err)
		}
	}
}

func TestConversationProjectionAndNeedsMeTransitions(t *testing.T) {
	t.Parallel()
	now := int64(1800000000000)
	repo, err := Open(t.Context(), Options{Path: ":memory:", Now: func() time.Time { return time.UnixMilli(now) }})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	ctx := t.Context()

	appendOne := func(eventType, data string) int64 {
		t.Helper()
		now += 100
		evs, err := repo.Store.Append(ctx, []eventstore.NewEvent{{
			Type: eventType, ProjectID: "prj_p", Data: json.RawMessage(data),
		}})
		if err != nil {
			t.Fatal(err)
		}
		return evs[0].Seq
	}

	appendOne("project.created", `{"name":"投影测试","coordinatorId":"crd_p"}`)
	appendOne("thread.created", `{"threadId":"thr_1","title":"线程一"}`)
	appendOne("artifact.created", `{"artifactId":"art_1","kind":"document","title":"文档一","content":"正文","author":"thr_1"}`)

	// System wake -> PendingIsUser = false
	appendOne("thread.nudged", `{"threadId":"thr_1"}`)
	if ok, err := repo.PendingIsUserMessage(ctx, "thr_1"); err != nil || ok {
		t.Fatalf("after nudge: ok=%v err=%v", ok, err)
	}

	// User feedback wake -> PendingIsUser = true, pending_feedback = 1
	fbSeq := appendOne("artifact.feedback", `{"artifactId":"art_1","round":1,"version":1,"notify":"thr_1","items":[],"images":[]}`)
	if ok, err := repo.PendingIsUserMessage(ctx, "thr_1"); err != nil || !ok {
		t.Fatalf("after feedback: ok=%v err=%v", ok, err)
	}

	// Withdraw feedback -> rolls back pending_seq to earlier thread.nudged -> PendingIsUser = false, pending_feedback = 0
	appendOne("artifact.feedback_withdrawn", fmt.Sprintf(`{"artifactId":"art_1","round":1,"notify":"thr_1","eventSeq":%d}`, fbSeq))
	if ok, err := repo.PendingIsUserMessage(ctx, "thr_1"); err != nil || ok {
		t.Fatalf("after withdraw rollback to nudge: ok=%v err=%v", ok, err)
	}
	// Withdrawing a middle entry leaves both wake boundaries unchanged.
	fbSeq = appendOne("artifact.feedback", `{"artifactId":"art_1","round":2,"version":1,"notify":"thr_1","items":[],"images":[]}`)
	appendOne("thread.nudged", `{"threadId":"thr_1"}`)
	if ok, err := repo.PendingIsUserMessage(ctx, "thr_1"); err != nil || !ok {
		t.Fatalf("nudge displaced unread feedback: ok=%v err=%v", ok, err)
	}
	appendOne("artifact.feedback_withdrawn", fmt.Sprintf(`{"artifactId":"art_1","round":2,"notify":"thr_1","eventSeq":%d}`, fbSeq))
	if ok, err := repo.PendingIsUserMessage(ctx, "thr_1"); err != nil || ok {
		t.Fatalf("withdrawn feedback still has priority: ok=%v err=%v", ok, err)
	}
	page, err := repo.ListGalleryArtifacts(ctx, GalleryArtifactsQuery{ProjectID: "prj_p", Status: "feedback_pending", IncludeCounts: true})
	if err != nil || len(page.Items) != 0 || page.Counts.FeedbackPending != 0 {
		t.Fatalf("after withdraw gallery = %+v counts=%+v err=%v", page.Items, page.Counts, err)
	}

	// Turn starts and finishes silently -> unreported -> appears in needsMe!
	appendOne("thread.started", `{"threadId":"thr_1"}`)
	appendOne("turn.started", `{"conversationId":"thr_1","turnId":"trn_1","model":"m"}`)
	appendOne("turn.step", `{"conversationId":"thr_1","turnId":"trn_1","text":"done","sawSeq":99,"finish":"stop","input":{},"usage":{}}`)
	appendOne("turn.finished", `{"conversationId":"thr_1","turnId":"trn_1","outcome":"completed"}`)
	if seq, err := repo.LastHandledSeq(ctx, "thr_1"); err != nil || seq != 99 {
		t.Fatalf("LastHandledSeq = %d, err = %v; want 99", seq, err)
	}
	allNeeds, err := repo.ListAllNeedsMe(ctx)
	if err != nil || len(allNeeds.Items) != 1 {
		t.Fatalf("silent thread should appear in ListAllNeedsMe: %+v err=%v", allNeeds.Items, err)
	}

	// Reporting idle clears unreported -> disappears from needsMe
	appendOne("thread.reported", `{"threadId":"thr_1","report":"idle","headline":"空闲","summary":"idle","artifacts":[]}`)
	allNeeds, err = repo.ListAllNeedsMe(ctx)
	if err != nil || len(allNeeds.Items) != 0 {
		t.Fatalf("reported idle thread should leave ListAllNeedsMe: %+v err=%v", allNeeds.Items, err)
	}

	// Interrupted turn sets pending_seq without user flag
	appendOne("turn.started", `{"conversationId":"thr_1","turnId":"trn_2","model":"m"}`)
	appendOne("turn.finished", `{"conversationId":"thr_1","turnId":"trn_2","outcome":"interrupted"}`)
	if ok, err := repo.PendingIsUserMessage(ctx, "thr_1"); err != nil || ok {
		t.Fatalf("interrupted turn should have PendingIsUser=false, got %v err=%v", ok, err)
	}
}

func TestSearchAsyncMicroBatchAndOnDemandFlush(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "search_async.sqlite")
	repo, err := Open(t.Context(), Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	prj, err := repo.CreateProject(ctx, new("搜索异步项目"), ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	art, err := repo.CreateArtifact(ctx, prj.ID, NewArtifact{
		Kind:    "document",
		Title:   "异步索引文档",
		Author:  prj.CoordinatorID,
		Content: "初始关键字 alpha_token_v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Immediate rapid revision should coalesce and on-demand Search must see v2 and not stale v1.
	if _, err := repo.ReviseArtifact(ctx, art.ID, ArtifactRevision{
		Title:   new("异步索引文档"),
		Author:  prj.CoordinatorID,
		Content: "更新后关键字 beta_token_v2",
		Reason:  "update",
	}); err != nil {
		t.Fatal(err)
	}

	hitV2, err := repo.Search(ctx, prj.ID, "beta_token_v2")
	if err != nil {
		t.Fatal(err)
	}
	if len(hitV2["artifacts"].([]object)) != 1 {
		t.Fatalf("expected on-demand flush hit for beta_token_v2, got %+v", hitV2)
	}
	hitV1, err := repo.Search(ctx, prj.ID, "alpha_token_v1")
	if err != nil {
		t.Fatal(err)
	}
	if len(hitV1["artifacts"].([]object)) != 0 {
		t.Fatalf("expected stale alpha_token_v1 removed, got %+v", hitV1)
	}

	// Post a message and verify background micro-batch catches up search_dirty without calling Search.
	if _, err := repo.Store.Append(ctx, []eventstore.NewEvent{{
		Type:      "message.posted",
		ProjectID: prj.ID,
		Data:      json.RawMessage(`{"conversationId":"` + prj.CoordinatorID + `","messageId":"msg_bg_1","author":"user","kind":"chat","content":"后台微批追平词 gamma_bg_token"}`),
	}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		var dirty int
		if err := repo.Store.DB().QueryRowContext(ctx, "SELECT count(*) FROM search_dirty").Scan(&dirty); err != nil {
			t.Fatal(err)
		}
		if dirty == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background search indexer did not drain search_dirty in time (remaining=%d)", dirty)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var indexed int
	if err := repo.Store.DB().QueryRowContext(ctx, "SELECT count(*) FROM search_text WHERE search_text MATCH '\"gamma_bg_token\"'").Scan(&indexed); err != nil || indexed != 1 {
		t.Fatalf("expected background FTS5 row for gamma_bg_token, count=%d err=%v", indexed, err)
	}

	// Write right before Close and confirm Close flushes search_dirty before closing SQLite.
	if _, err := repo.Store.Append(ctx, []eventstore.NewEvent{{
		Type:      "message.posted",
		ProjectID: prj.ID,
		Data:      json.RawMessage(`{"conversationId":"` + prj.CoordinatorID + `","messageId":"msg_close_1","author":"user","kind":"chat","content":"关闭前落盘词 delta_close_token"}`),
	}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}

	rawDB, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	var remainingDirty, closeMatch int
	if err := rawDB.QueryRowContext(ctx, "SELECT count(*) FROM search_dirty").Scan(&remainingDirty); err != nil || remainingDirty != 0 {
		t.Fatalf("after Close search_dirty = %d, err = %v; want 0", remainingDirty, err)
	}
	if err := rawDB.QueryRowContext(ctx, "SELECT count(*) FROM search_text WHERE search_text MATCH '\"delta_close_token\"'").Scan(&closeMatch); err != nil || closeMatch != 1 {
		t.Fatalf("after Close search_text match = %d, err = %v; want 1", closeMatch, err)
	}
}
