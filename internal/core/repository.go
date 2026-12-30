package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/files"
	"github.com/daidr/Ariadne/internal/schema"
)

var projectionTables = []string{"projects", "threads", "thread_repo_baselines", "attentions", "attention_waiters", "messages", "todos", "memories", "knowledge_settings", "knowledge_inputs", "knowledge_evidence", "knowledge_forgotten_quotes", "knowledge", "knowledge_shares", "notices", "conversations", "transcript", "plan_nodes", "plan_edges", "plan_revisions", "plan_proposals", "plan_node_issues", "issue_writes", "project_delegations", "used_approvals", "artifacts", "artifact_versions", "artifact_comments", "artifact_feedback", "reviews", "prompts", "search_dirty", "search_docs", "search_text", "pulse_spans", "pulse_markers", "usage_tool_calls", "usage_turns", "usage_activity"}

// DomainProjection preserves the dependency order of the original projections.
type DomainProjection struct {
	Now func() time.Time
}

func (projection DomainProjection) now() int64 {
	if projection.Now != nil {
		return projection.Now().UnixMilli()
	}
	return time.Now().UnixMilli()
}

func (DomainProjection) Forget(ctx context.Context, tx *sql.Tx, projectID string) error {
	return (LifecycleProjection{}).Forget(ctx, tx, projectID)
}
func (projection DomainProjection) Setup(ctx context.Context, tx *sql.Tx) error {
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > schema.Version {
		return fmt.Errorf("database projection version %d is newer than supported version %d", version, schema.Version)
	}
	if version == 67 {
		// Tool output remains in the event log. The transcript only needs its
		// lookup fields and any associated files.
		if _, err := tx.ExecContext(ctx, `UPDATE transcript SET payload = json_remove(payload, '$.content')
		 WHERE kind = 'tool' AND json_type(payload, '$.content') = 'text'
		 AND length(CAST(json_extract(payload, '$.content') AS BLOB)) >= ?
		 AND EXISTS (
		  SELECT 1 FROM events e WHERE e.seq = transcript.seq AND e.project_id = transcript.project_id
		  AND e.type = 'tool.finished' AND json_extract(e.data, '$.conversationId') = transcript.conversation_id
		  AND json_extract(e.data, '$.content') = json_extract(transcript.payload, '$.content')
		 )`, inlineToolOutputLimit); err != nil {
			return err
		}
	}
	if version == 67 || version == 68 {
		if err := addColumnIfMissing(ctx, tx, "threads", "workspace_source_id", "TEXT"); err != nil {
			return err
		}
		if err := addColumnIfMissing(ctx, tx, "threads", "changed_seq", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE threads SET workspace_source_id = (
		 SELECT json_extract(e.data, '$.sourceId') FROM events e
		 WHERE e.project_id = threads.project_id
		  AND e.type = 'workspace.opened'
		  AND json_extract(e.data, '$.sourceId') IS NOT NULL
		  AND json_extract(e.data, '$.threadId') = threads.id
		 ORDER BY e.seq DESC LIMIT 1
		) WHERE workspace_source_id IS NULL AND workspace_label IS NOT NULL`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE threads SET changed_seq = coalesce((SELECT max(seq) FROM events WHERE project_id = threads.project_id), 0)
		 WHERE changed_seq = 0`); err != nil {
			return err
		}
	}
	if version == 67 || version == 68 || version == 69 {
		if err := addColumnIfMissing(ctx, tx, "plan_nodes", "group_name", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if version == 67 || version == 68 || version == 69 || version == 70 {
		if err := addColumnIfMissing(ctx, tx, "threads", "effort", "TEXT"); err != nil {
			return err
		}
	}
	if version == 67 || version == 68 || version == 69 || version == 70 || version == 71 {
		for _, col := range []struct {
			table, name, def string
		}{
			{"artifact_comments", "reopened_by", "TEXT"},
			{"artifact_comments", "reopened_at", "INTEGER"},
			{"artifact_feedback", "fingerprints", "TEXT NOT NULL DEFAULT '[]'"},
			{"artifact_feedback", "withdrawn_at", "INTEGER"},
			{"artifact_feedback", "event_seq", "INTEGER NOT NULL DEFAULT 0"},
			{"transcript", "woke", "INTEGER NOT NULL DEFAULT 0"},
		} {
			if err := addColumnIfMissing(ctx, tx, col.table, col.name, col.def); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE transcript SET woke = 1
		 WHERE woke = 0
		  AND (kind = 'message' OR (kind = 'note' AND coalesce(json_extract(payload, '$.type'), '') NOT IN (
		   'user-reacted', 'instructions-changed', 'thread-stopped-by-user', 'thread-auto-started',
		   'thread-reviewed', 'reference-ended', 'artifact-feedback-reminder', 'artifact-edited'
		  )))
		  AND EXISTS (
		   SELECT 1 FROM conversations c
		   WHERE c.id = transcript.conversation_id
		    AND c.pending_seq > 0
		    AND transcript.seq >= c.pending_since
		    AND transcript.seq <= c.pending_seq
		  )`); err != nil {
			return err
		}
	}
	if version >= 67 && version <= 75 {
		if err := addColumnIfMissing(ctx, tx, "artifacts", "has_prototype", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := addColumnIfMissing(ctx, tx, "artifacts", "pending_actions", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := backfillArtifactGalleryMetadata(ctx, tx); err != nil {
			return err
		}
	}
	if version >= 67 && version <= 76 {
		for _, col := range []struct {
			table, name, def string
		}{
			{"artifacts", "pending_feedback", "INTEGER NOT NULL DEFAULT 0"},
			{"conversations", "pending_is_user", "INTEGER NOT NULL DEFAULT 0"},
			{"conversations", "last_handled_seq", "INTEGER NOT NULL DEFAULT 0"},
			{"conversations", "unreported", "INTEGER NOT NULL DEFAULT 0"},
		} {
			if err := addColumnIfMissing(ctx, tx, col.table, col.name, col.def); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE artifacts SET pending_feedback = (
		 SELECT COUNT(*) FROM artifact_feedback f
		 WHERE f.artifact_id = artifacts.id AND f.done_at IS NULL AND f.withdrawn_at IS NULL
		)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE conversations SET
		 last_handled_seq = coalesce((
		  SELECT max(CAST(json_extract(t.payload, '$.sawSeq') AS INTEGER))
		  FROM transcript t WHERE t.conversation_id = conversations.id AND t.kind = 'step'
		 ), 0),
		 unreported = CASE WHEN role = 'thread' AND last_turn_at IS NOT NULL
		  AND coalesce((SELECT t.reported_at FROM threads t WHERE t.id = conversations.id), 0) < last_turn_at
		 THEN 1 ELSE 0 END`); err != nil {
			return err
		}
	}
	if version == schema.Version {
		return schema.Create(ctx, tx)
	}
	if version >= 67 && version < schema.Version {
		if err := schema.Create(ctx, tx); err != nil {
			return err
		}
		if version < 84 {
			if err := addColumnIfMissing(ctx, tx, "messages", "excerpts", "TEXT"); err != nil {
				return err
			}
		}
		if version <= 78 {
			// Earlier versions classified only the last wake in a pending window.
			if _, err := tx.ExecContext(ctx, "UPDATE conversations SET pending_is_user = "+pendingUserFromSQL("conversations.pending_since")+" WHERE pending_seq > 0"); err != nil {
				return err
			}
		}
		if version <= 74 {
			if err := backfillPulse(ctx, tx, projection.now()); err != nil {
				return err
			}
		}
		if version == 80 || version == 81 {
			if err := addColumnIfMissing(ctx, tx, "usage_activity", "missing_cache", "INTEGER NOT NULL DEFAULT 0"); err != nil {
				return err
			}
		}
		if version >= 80 && version <= 82 {
			if err := addColumnIfMissing(ctx, tx, "usage_activity", "partial_usage", "INTEGER NOT NULL DEFAULT 0"); err != nil {
				return err
			}
		}
		if version < 81 {
			if version == 80 {
				if _, err := tx.ExecContext(ctx, "DROP INDEX IF EXISTS usage_step"); err != nil {
					return err
				}
			}
			if err := backfillUsage(ctx, tx); err != nil {
				return err
			}
		}
		if version <= 82 {
			for _, col := range []string{"incomplete_tokens", "incomplete_cache"} {
				if err := addColumnIfMissing(ctx, tx, "conversations", col, "INTEGER NOT NULL DEFAULT 0"); err != nil {
					return err
				}
			}
			// Backfill only once from the normalized samples, not on each project load.
			_, err := tx.ExecContext(ctx, `UPDATE conversations AS c SET
 incomplete_tokens=g.tokens, incomplete_cache=g.cache
 FROM (SELECT conversation_id,
 max(partial_usage OR input IS NULL OR output IS NULL) AS tokens,
 max(missing_cache OR input IS NULL OR (input>0 AND cached IS NULL) OR coalesce(cached,0)+coalesce(cache_write,0)>input) AS cache
 FROM usage_activity WHERE kind IN ('step','research','search','summary') GROUP BY conversation_id) g
 WHERE c.id=g.conversation_id AND (g.tokens OR g.cache)`)
			return err
		}
		return nil
	}
	if err := dropProjectionTables(ctx, tx); err != nil {
		return err
	}
	if err := schema.Create(ctx, tx); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT seq, id, type, project_id, data, at FROM events ORDER BY seq")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var event eventstore.Event
		var data string
		if err := rows.Scan(&event.Seq, &event.ID, &event.Type, &event.ProjectID, &data, &event.At); err != nil {
			return err
		}
		event.Data = json.RawMessage(data)
		if err := projection.Apply(ctx, tx, event); err != nil {
			return fmt.Errorf("replay event %d (%s): %w", event.Seq, event.Type, err)
		}
	}
	return rows.Err()
}
func (DomainProjection) Apply(ctx context.Context, tx *sql.Tx, e eventstore.Event) error {
	var d object
	if err := json.Unmarshal(e.Data, &d); err != nil {
		return err
	}
	w := &projectionWriter{ctx: ctx, tx: tx}
	if e.Type == "prompt.recorded" {
		w.run("INSERT OR IGNORE INTO prompts (project_id, hash, content) VALUES (?, ?, ?)", e.ProjectID, d["hash"], d["content"])
	}
	if w.err != nil {
		return w.err
	}
	var beforePR object
	if e.Type == "pull_request.synced" {
		if row := w.one("SELECT pull_request FROM threads WHERE id = ?", d["threadId"]); row != nil {
			beforePR = asObject(w.parsed(row, "pull_request", nil))
		}
	}
	if err := projectEvent(w, e, d); err != nil {
		return err
	}
	threadEvent(w, e, d)
	delegationEvent(w, e, d)
	attentionEvent(w, e, d)
	messageEvent(w, e, d)
	todoEvent(w, e, d)
	noticeEvent(w, e, d)
	memoryEvent(w, e, d)
	conversationEvent(w, e, d)
	usageEvent(w, e, d)
	planEvent(w, e, d)
	artifactEvent(w, e, d)
	knowledgeEvent(w, e, d, beforePR)
	reviewEvent(w, e, d)
	searchEvent(w, e, d)
	transcriptEvent(w, e, d)
	pulseEvent(w, e, d, beforePR)
	return w.err
}
func addColumnIfMissing(ctx context.Context, tx *sql.Tx, table, column, definition string) error {
	var exists int
	err := tx.QueryRowContext(ctx, "SELECT 1 FROM pragma_table_info(?) WHERE name = ?", table, column).Scan(&exists)
	if err == nil {
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}
	_, err = tx.ExecContext(ctx, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, definition))
	return err
}

func backfillArtifactGalleryMetadata(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT id, kind, content FROM artifacts")
	if err != nil {
		return err
	}
	type artifactRow struct {
		id, kind, content string
	}
	var items []artifactRow
	for rows.Next() {
		var item artifactRow
		if err := rows.Scan(&item.id, &item.kind, &item.content); err != nil {
			_ = rows.Close()
			return err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, item := range items {
		meta := computeArtifactMetadata(item.kind, item.content)
		hasProto := 0
		if meta.hasPrototype {
			hasProto = 1
		}
		if _, err := tx.ExecContext(
			ctx,
			"UPDATE artifacts SET preview = ?, has_prototype = ?, pending_actions = ? WHERE id = ?",
			encoded(meta.preview), hasProto, meta.pendingActions, item.id,
		); err != nil {
			return err
		}
		if item.kind == "whiteboard" {
			var docID int64
			err := tx.QueryRowContext(ctx, "SELECT id FROM search_docs WHERE kind = 'artifact' AND ref_id = ?", item.id).Scan(&docID)
			if err == nil {
				if _, err := tx.ExecContext(ctx, "UPDATE search_text SET body = ? WHERE rowid = ?", searchText(item.kind, item.content), docID); err != nil {
					return err
				}
			} else if err != sql.ErrNoRows {
				return err
			}
		}
	}
	return nil
}

func dropProjectionTables(ctx context.Context, tx *sql.Tx) error {
	for _, table := range projectionTables {
		if _, err := tx.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
			return err
		}
	}
	return nil
}

type Options struct {
	Path     string
	BlobsDir string
	Now      func() time.Time
}

// Repository owns persistence and read models. The HTTP server and agent runtime
// are separate services; opening a repository never starts network or agent work.
type Repository struct {
	Store *eventstore.Store
	Reader
	searchIndexer *searchIndexer
	// Active external writes belong to this process; persisted unfinished writes
	// from an earlier process are reported as uncertain. Access uses the store's
	// writer lock, and entries are released on completion, deletion, and close.
	issueWrites map[string]activeIssueWrite
	closeOnce   sync.Once
	closeErr    error
}

func Open(ctx context.Context, options Options) (*Repository, error) {
	store, err := eventstore.Open(ctx, eventstore.Options{Path: options.Path, BlobsDir: options.BlobsDir, Now: options.Now, Projections: []eventstore.Projection{DomainProjection{Now: options.Now}}, Check: func(ctx context.Context, tx *sql.Tx, e eventstore.NewEvent) error {
		if e.Type == "project.created" {
			return nil
		}
		var known int
		err := tx.QueryRowContext(ctx, "SELECT 1 FROM projects WHERE id = ?", e.ProjectID).Scan(&known)
		if err == sql.ErrNoRows {
			return domainerr.NotFound(e.ProjectID)
		}
		return err
	}})
	if err != nil {
		return nil, err
	}
	indexer := newSearchIndexer(store)
	return &Repository{
		Store:         store,
		Reader:        Reader{DB: store.DB(), Now: options.Now, blobsDir: store.BlobsDir(), flushSearch: indexer.Flush},
		searchIndexer: indexer,
		issueWrites:   make(map[string]activeIssueWrite),
	}, nil
}

// FlushSearch drains all pending asynchronous FTS5 search index updates.
func (repo *Repository) FlushSearch(ctx context.Context) error {
	return repo.searchIndexer.Flush(ctx)
}

func (repo *Repository) Close() error {
	repo.closeOnce.Do(func() {
		repo.searchIndexer.Close()
		repo.closeErr = repo.Store.Close()
		clear(repo.issueWrites)
	})
	return repo.closeErr
}
func (repo *Repository) Rebuild(ctx context.Context) error {
	if err := repo.Store.Rebuild(ctx, dropProjectionTables); err != nil {
		return err
	}
	return repo.FlushSearch(ctx)
}
func (repo *Repository) backupsDir() string {
	if dbPath := repo.Store.Path(); dbPath != "" {
		return filepath.Join(filepath.Dir(dbPath), "backups")
	}
	return ""
}

func (repo *Repository) DeleteProject(ctx context.Context, projectID string) error {
	var claimedBlobs []string
	blobsDir := repo.Store.BlobsDir()
	err := repo.Store.Within(ctx, func(tx *eventstore.Transaction) error {
		var known int
		if err := tx.SQL().QueryRowContext(ctx, "SELECT 1 FROM projects WHERE id = ?", projectID).Scan(&known); err == sql.ErrNoRows {
			return domainerr.NotFound(projectID)
		} else if err != nil {
			return err
		}
		var running int
		if err := tx.SQL().QueryRowContext(ctx, "SELECT count(*) FROM conversations WHERE project_id = ? AND turn_id IS NOT NULL", projectID).Scan(&running); err != nil {
			return err
		}
		if running > 0 {
			return domainerr.New("error.projectBusy", nil)
		}
		var candidateDigests []string
		if blobsDir != "" {
			rows, err := tx.SQL().QueryContext(ctx, "SELECT DISTINCT sha256 FROM files WHERE project_id = ?", projectID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var digest string
				if err := rows.Scan(&digest); err != nil {
					_ = rows.Close()
					return err
				}
				if files.IsValidSHA256(digest) {
					candidateDigests = append(candidateDigests, digest)
				}
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			if err := rows.Close(); err != nil {
				return err
			}
		}
		if err := endProjectDelegations(ctx, tx, projectID); err != nil {
			return err
		}
		_, err := tx.Purge(projectID, eventstore.NewEvent{Type: "project.deleted", ProjectID: projectID, Data: json.RawMessage(`{}`)}, nil)
		if err != nil {
			return err
		}
		var unreferenced []string
		if blobsDir != "" && len(candidateDigests) > 0 {
			for _, digest := range candidateDigests {
				var stillUsed int
				queryErr := tx.SQL().QueryRowContext(ctx, "SELECT 1 FROM files WHERE sha256 = ? LIMIT 1", digest).Scan(&stillUsed)
				if queryErr == sql.ErrNoRows {
					unreferenced = append(unreferenced, digest)
				} else if queryErr != nil {
					return queryErr
				}
			}
		}
		tx.AfterCommit(func() {
			for id, write := range repo.issueWrites {
				if write.ProjectID == projectID {
					delete(repo.issueWrites, id)
				}
			}
			if blobsDir != "" && len(unreferenced) > 0 {
				claimedBlobs = files.ClaimUnpinnedForDeletion(blobsDir, unreferenced)
			}
		})
		return nil
	})
	if err != nil {
		return err
	}
	if len(claimedBlobs) > 0 {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_ = files.DeleteClaimedBlobs(cleanupCtx, blobsDir, repo.backupsDir(), claimedBlobs)
	}
	return nil
}
