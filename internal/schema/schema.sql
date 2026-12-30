CREATE TABLE artifact_comments (
      id TEXT PRIMARY KEY,
      artifact_id TEXT NOT NULL,
      quote TEXT NOT NULL,
      -- On a whiteboard: the item or connector (JSON), see ArtifactCommentAnchor.
      anchor TEXT,
      comments TEXT NOT NULL,
      resolved_by TEXT,
      resolved_at INTEGER,
      reopened_by TEXT,
      reopened_at INTEGER,
      created_at INTEGER NOT NULL
    );

CREATE TABLE artifact_feedback (
      artifact_id TEXT NOT NULL,
      round INTEGER NOT NULL,
      version INTEGER NOT NULL,
      notify TEXT NOT NULL,
      items TEXT NOT NULL,
      images TEXT NOT NULL,
      fingerprints TEXT NOT NULL DEFAULT '[]',
      withdrawn_at INTEGER,
      event_seq INTEGER NOT NULL DEFAULT 0,
      done_by TEXT,
      done_at INTEGER,
      summary TEXT,
      created_at INTEGER NOT NULL,
      PRIMARY KEY (artifact_id, round)
    );

CREATE TABLE artifact_shared (
    artifact_id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    state BLOB NOT NULL,
    updated_at INTEGER NOT NULL
  );

CREATE TABLE artifact_versions (
      artifact_id TEXT NOT NULL,
      version INTEGER NOT NULL,
      title TEXT NOT NULL,
      content TEXT NOT NULL,
      author TEXT NOT NULL,
      reason TEXT NOT NULL,
      created_at INTEGER NOT NULL,
      PRIMARY KEY (artifact_id, version)
    );

CREATE TABLE artifacts (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL,
      kind TEXT NOT NULL,
      title TEXT NOT NULL,
      node_id TEXT,
      version INTEGER NOT NULL,
      content TEXT NOT NULL,
      -- The summary lists show (JSON), worked out once per version rather than per list.
      preview TEXT NOT NULL,
      created_by TEXT NOT NULL,
      updated_by TEXT NOT NULL,
      -- The agent that wrote it last; it hears about the user's edits.
      last_agent TEXT,
      open_comments INTEGER NOT NULL DEFAULT 0,
      commented_at INTEGER NOT NULL DEFAULT 0,
      has_prototype INTEGER NOT NULL DEFAULT 0,
      pending_actions INTEGER NOT NULL DEFAULT 0,
      pending_feedback INTEGER NOT NULL DEFAULT 0,
      created_at INTEGER NOT NULL,
      updated_at INTEGER NOT NULL
    );

CREATE TABLE attention_waiters (
      attention_id TEXT NOT NULL,
      thread_id TEXT NOT NULL,
      PRIMARY KEY (attention_id, thread_id)
    );

CREATE TABLE attentions (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL,
      thread_id TEXT,
      conversation_id TEXT,
      message_id TEXT,
      block TEXT NOT NULL,
      closed INTEGER NOT NULL DEFAULT 0,
      answer TEXT,
      withdrawn TEXT,
      approved INTEGER,
      purpose TEXT,
      created_at INTEGER NOT NULL,
      -- The event that last changed what the row shows, for pages that fetch only changes.
      changed_seq INTEGER NOT NULL DEFAULT 0
    );

CREATE TABLE conversations (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL,
      role TEXT NOT NULL,
      pending_seq INTEGER NOT NULL DEFAULT 0,
      pending_since INTEGER NOT NULL DEFAULT 0,
      pending_is_user INTEGER NOT NULL DEFAULT 0,
      last_handled_seq INTEGER NOT NULL DEFAULT 0,
      unreported INTEGER NOT NULL DEFAULT 0,
      turn_id TEXT,
      turn_started_seq INTEGER,
      turn_started_at INTEGER,
      -- When its newest turn started, kept after it ends: was there a report since?
      last_turn_at INTEGER,
      model TEXT,
      last_outcome TEXT,
      last_error TEXT,
      input_tokens INTEGER NOT NULL DEFAULT 0,
      output_tokens INTEGER NOT NULL DEFAULT 0,
      cached_tokens INTEGER NOT NULL DEFAULT 0,
      cache_write_tokens INTEGER NOT NULL DEFAULT 0,
      reasoning_tokens INTEGER NOT NULL DEFAULT 0,
      incomplete_tokens INTEGER NOT NULL DEFAULT 0,
      incomplete_cache INTEGER NOT NULL DEFAULT 0,
      cost_usd REAL NOT NULL DEFAULT 0,
      cost_cny REAL NOT NULL DEFAULT 0,
      context_tokens INTEGER NOT NULL DEFAULT 0,
      instructions TEXT,
      activity TEXT,
      -- The turn went on with the fallback model.
      fallback INTEGER NOT NULL DEFAULT 0,
      compactions INTEGER NOT NULL DEFAULT 0,
      wait_id TEXT,
      wait_until INTEGER,
      wait_note TEXT
    );

CREATE TABLE events (
      seq INTEGER PRIMARY KEY AUTOINCREMENT,
      id TEXT NOT NULL UNIQUE,
      type TEXT NOT NULL,
      project_id TEXT NOT NULL,
      data TEXT NOT NULL,
      at INTEGER NOT NULL
    );

CREATE TABLE files (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    mime TEXT NOT NULL,
    size INTEGER NOT NULL,
    sha256 TEXT NOT NULL,
    data BLOB NOT NULL,
    created_at INTEGER NOT NULL
  );

CREATE TABLE issue_writes (
      attention_id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL,
      purpose TEXT NOT NULL,
      thread_id TEXT NOT NULL,
      tracker TEXT NOT NULL,
      number INTEGER NOT NULL,
      action TEXT NOT NULL,
      status TEXT NOT NULL,
      url TEXT,
      written_seq INTEGER
    );

CREATE TABLE knowledge_settings (
      project_id TEXT PRIMARY KEY,
      enabled_seq INTEGER NOT NULL
    );

-- Only material produced while the project opted in enters the extraction queue.
CREATE TABLE knowledge_inputs (
      project_id TEXT NOT NULL, key TEXT NOT NULL, seq INTEGER NOT NULL UNIQUE,
      source TEXT NOT NULL, source_id TEXT NOT NULL, version INTEGER NOT NULL,
      conversation TEXT NOT NULL, title TEXT NOT NULL, url TEXT NOT NULL,
      content TEXT NOT NULL, pending INTEGER NOT NULL, retry_at INTEGER NOT NULL DEFAULT 0,
      failures INTEGER NOT NULL DEFAULT 0,
      PRIMARY KEY (project_id, key)
    );
CREATE INDEX knowledge_pending ON knowledge_inputs (pending, retry_at, seq);
CREATE INDEX knowledge_context ON knowledge_inputs (project_id, conversation, seq);
-- All quotes in a single extraction support one another. A different
-- extraction can independently support the same normalized conclusion.
CREATE TABLE knowledge_evidence (
      project_id TEXT NOT NULL, id TEXT NOT NULL, group_seq INTEGER NOT NULL,
      seq INTEGER NOT NULL, quote TEXT NOT NULL,
      PRIMARY KEY (project_id, id, group_seq, seq, quote)
    );
CREATE INDEX knowledge_by_source ON knowledge_evidence (project_id, seq);

-- A source-local passage fingerprint survives re-sync without preserving text.
CREATE TABLE knowledge_forgotten_quotes (
      project_id TEXT NOT NULL, digest TEXT NOT NULL,
      PRIMARY KEY (project_id, digest)
    );

-- Source identities are local to the owning project. A forgotten automatic
-- source keeps only its key, so a later sync cannot recreate its contents.
CREATE TABLE knowledge (
      project_id TEXT NOT NULL,
      id TEXT NOT NULL,
      source TEXT NOT NULL,
      source_id TEXT NOT NULL DEFAULT '',
      source_version INTEGER NOT NULL DEFAULT 0,
      search_text TEXT NOT NULL,
      title TEXT NOT NULL,
      body TEXT NOT NULL,
      topic TEXT NOT NULL,
      url TEXT NOT NULL DEFAULT '',
      revision INTEGER NOT NULL,
      updated_at INTEGER NOT NULL,
      forgotten INTEGER NOT NULL DEFAULT 0,
      PRIMARY KEY (project_id, id)
    );
CREATE INDEX knowledge_recent ON knowledge (forgotten, revision DESC);
CREATE INDEX knowledge_source ON knowledge (project_id, source, source_id);

CREATE TABLE knowledge_shares (
      project_id TEXT NOT NULL,
      id TEXT NOT NULL,
      recipient TEXT NOT NULL,
      PRIMARY KEY (project_id, id, recipient)
    );
CREATE INDEX knowledge_recipient ON knowledge_shares (recipient, project_id, id);

CREATE TABLE memories (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL,
      text TEXT NOT NULL,
      author TEXT NOT NULL,
      created_at INTEGER NOT NULL,
      updated_at INTEGER NOT NULL
    );

CREATE TABLE messages (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL,
      conversation_id TEXT NOT NULL,
      author TEXT NOT NULL,
      kind TEXT NOT NULL,
      content TEXT NOT NULL,
      created_at INTEGER NOT NULL,
      edited_at INTEGER,
      edit_reason TEXT,
      original_content TEXT,
      read_at INTEGER,
      edited_since_read INTEGER NOT NULL DEFAULT 0,
      blocks TEXT,
      attachments TEXT,
      mentions TEXT,
      comments TEXT,
      -- On a relay: the user's messages it passes along. On a user's message: the relays
      -- that passed it to threads.
      cites TEXT,
      relayed_to TEXT,
      -- Passages attached by the user, with their optional annotations.
      excerpts TEXT,
      -- The message it answers (JSON QuotedMessage), and the emojis on it (JSON Reaction[]).
      reply_to TEXT,
      reactions TEXT,
      -- The event that last changed the row, for pages that fetch only changes.
      changed_seq INTEGER NOT NULL DEFAULT 0
    );

CREATE TABLE notices (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL,
      conversation_id TEXT NOT NULL,
      kind TEXT NOT NULL,
      payload TEXT NOT NULL,
      undone INTEGER NOT NULL DEFAULT 0,
      created_at INTEGER NOT NULL,
      -- The event that last changed the row, for pages that fetch only changes.
      changed_seq INTEGER NOT NULL DEFAULT 0
    );

CREATE TABLE plan_edges (
      project_id TEXT NOT NULL,
      from_id TEXT NOT NULL,
      to_id TEXT NOT NULL,
      changed_in TEXT,
      PRIMARY KEY (project_id, from_id, to_id)
    );

CREATE TABLE plan_node_issues (
      project_id TEXT NOT NULL,
      node_id TEXT NOT NULL,
      tracker TEXT NOT NULL,
      number INTEGER NOT NULL,
      title TEXT NOT NULL,
      url TEXT NOT NULL,
      linked_by TEXT NOT NULL,
      seq INTEGER NOT NULL,
      PRIMARY KEY (project_id, node_id, tracker, number)
    );

CREATE TABLE plan_nodes (
      id TEXT NOT NULL,
      project_id TEXT NOT NULL,
      kind TEXT NOT NULL,
      title TEXT NOT NULL,
      description TEXT NOT NULL,
      acceptance TEXT NOT NULL,
      group_name TEXT NOT NULL DEFAULT '',
      position INTEGER NOT NULL,
      changed_in TEXT,
      created_at INTEGER NOT NULL,
      updated_at INTEGER NOT NULL,
      PRIMARY KEY (project_id, id)
    );

CREATE TABLE plan_proposals (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL,
      attention_id TEXT NOT NULL UNIQUE,
      reason TEXT NOT NULL,
      ops TEXT NOT NULL,
      revert_of TEXT,
      status TEXT NOT NULL,
      stale_reason TEXT,
      created_at INTEGER NOT NULL
    );

CREATE TABLE plan_revisions (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL,
      author TEXT NOT NULL,
      reason TEXT NOT NULL,
      ops TEXT NOT NULL,
      inverse TEXT NOT NULL,
      revert_of TEXT,
      reverted_by TEXT,
      proposal_id TEXT,
      seq INTEGER NOT NULL,
      created_at INTEGER NOT NULL
    );

CREATE TABLE project_delegations (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL,
  target_id TEXT NOT NULL,
  task_key TEXT NOT NULL,
  thread_id TEXT,
  snapshot TEXT NOT NULL,
  changed_seq INTEGER NOT NULL,
  UNIQUE(project_id, target_id, task_key)
);
CREATE INDEX project_delegations_target ON project_delegations(target_id, changed_seq);
CREATE INDEX project_delegations_thread ON project_delegations(thread_id) WHERE thread_id IS NOT NULL;

CREATE TABLE projects (
      id TEXT PRIMARY KEY,
      name TEXT NOT NULL,
      coordinator_id TEXT NOT NULL,
      source TEXT,
      -- Sources the project only reads, as JSON.
      reference_sources TEXT NOT NULL DEFAULT '[]',
      slots INTEGER,
      mcp TEXT NOT NULL DEFAULT '[]',
      settings TEXT,
      -- What Ariadne found out about the repository itself (JSON, ProjectDetected).
      detected TEXT,
      -- The user paused its autopilot; and the event at which it last went on (switched on
      -- or resumed).
      autopilot_paused INTEGER NOT NULL DEFAULT 0,
      autopilot_since INTEGER,
      -- Its name is only the start of the user's first words, until someone names it.
      unnamed INTEGER NOT NULL DEFAULT 0,
      created_at INTEGER NOT NULL,
      updated_at INTEGER NOT NULL
    );

CREATE TABLE prompts (
      project_id TEXT NOT NULL,
      hash TEXT NOT NULL,
      content TEXT NOT NULL,
      PRIMARY KEY (project_id, hash)
    );

-- Stable turn numbers and trace bounds, even when only a slice of a day is shown.
CREATE TABLE usage_turns (
      seq INTEGER PRIMARY KEY,
      project_id TEXT NOT NULL,
      conversation_id TEXT NOT NULL,
      turn_id TEXT NOT NULL,
      ordinal INTEGER NOT NULL,
      end_seq INTEGER
    );

CREATE INDEX usage_turns_conversation ON usage_turns (project_id, conversation_id, seq);

-- One row per accounted request, retry or completed tool. Never copy prompts or results.
CREATE TABLE usage_activity (
      seq INTEGER PRIMARY KEY,
      project_id TEXT NOT NULL,
      conversation_id TEXT NOT NULL,
      turn_seq INTEGER,
      at INTEGER NOT NULL,
      kind TEXT NOT NULL,
      model TEXT NOT NULL,
      input INTEGER,
      output INTEGER,
      cached INTEGER,
      cache_write INTEGER,
      reasoning INTEGER,
      currency TEXT,
      amount REAL,
      duration_ms INTEGER,
      tool TEXT,
      failed INTEGER,
      trace_key TEXT,
      missing_cache INTEGER NOT NULL DEFAULT 0,
      partial_usage INTEGER NOT NULL DEFAULT 0
    );

CREATE INDEX usage_time ON usage_activity (at);
CREATE INDEX usage_project_time ON usage_activity (project_id, at);
CREATE INDEX usage_conversation_time ON usage_activity (conversation_id, at);
-- Only open turns need a mapping. A tool completion can then find its
-- initiating step without reparsing any arguments, prompt or output.
CREATE TABLE usage_tool_calls (
      turn_seq INTEGER NOT NULL,
      call_id TEXT NOT NULL,
      step_seq INTEGER NOT NULL,
      PRIMARY KEY (turn_seq, call_id)
    ) WITHOUT ROWID;

CREATE TABLE pulse_markers (
      seq INTEGER PRIMARY KEY,
      project_id TEXT NOT NULL,
      conversation_id TEXT NOT NULL DEFAULT '',
      related_thread_id TEXT,
      kind TEXT NOT NULL,
      at INTEGER NOT NULL,
      label TEXT NOT NULL DEFAULT ''
    );

CREATE TABLE pulse_spans (
      id INTEGER PRIMARY KEY AUTOINCREMENT,
      project_id TEXT NOT NULL,
      conversation_id TEXT NOT NULL,
      stage TEXT NOT NULL,
      occupies_slot INTEGER NOT NULL DEFAULT 0,
      started_at INTEGER NOT NULL,
      ended_at INTEGER,
      seq_start INTEGER NOT NULL,
      seq_end INTEGER,
      label TEXT NOT NULL DEFAULT ''
    );

CREATE TABLE push_subscriptions (
      id TEXT PRIMARY KEY,
      endpoint TEXT NOT NULL UNIQUE,
      p256dh TEXT NOT NULL,
      auth TEXT NOT NULL,
      label TEXT NOT NULL DEFAULT '',
      user_agent TEXT NOT NULL DEFAULT '',
      created_at INTEGER NOT NULL,
      last_used_at INTEGER,
      last_error TEXT
    );

CREATE TABLE reviews (
      id INTEGER PRIMARY KEY,
      project_id TEXT NOT NULL,
      thread_id TEXT NOT NULL,
      reviewer_id TEXT NOT NULL,
      round INTEGER NOT NULL,
      head TEXT,
      requested_at INTEGER NOT NULL,
      verdict TEXT,
      summary TEXT,
      comments TEXT NOT NULL DEFAULT '[]',
      replies TEXT,
      submitted_at INTEGER,
      abandoned_at INTEGER
    );

CREATE TABLE search_docs (
      id INTEGER PRIMARY KEY,
      project_id TEXT NOT NULL,
      kind TEXT NOT NULL,
      ref_id TEXT NOT NULL UNIQUE,
      conversation_id TEXT,
      at INTEGER NOT NULL
    );

CREATE VIRTUAL TABLE search_text USING fts5(title, body, tokenize = 'trigram');

CREATE TABLE search_dirty (
      doc_id INTEGER PRIMARY KEY,
      project_id TEXT NOT NULL,
      generation INTEGER NOT NULL DEFAULT 1
    );

CREATE TABLE thread_repo_baselines (
      project_id TEXT NOT NULL,
      thread_id TEXT NOT NULL,
      source_id TEXT NOT NULL,
      repo_path TEXT NOT NULL,
      base_head TEXT NOT NULL,
      base_branch TEXT NOT NULL DEFAULT '',
      PRIMARY KEY (thread_id, source_id, repo_path)
    );

CREATE TABLE threads (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL,
      title TEXT NOT NULL,
      node_id TEXT,
      started INTEGER NOT NULL DEFAULT 0,
      last_report TEXT,
      last_summary TEXT,
      last_headline TEXT,
      -- Ids of the artifacts it pointed the user to (JSON), shown by their current titles.
      last_artifacts TEXT NOT NULL DEFAULT '[]',
      reported_at INTEGER,
      reported_head TEXT,
      -- When it was last told to report after a turn that ended without one.
      nudged_at INTEGER,
      workspace_source_id TEXT,
      workspace_label TEXT,
      workspace_branch TEXT,
      workspace_base TEXT,
      workspace_removed INTEGER NOT NULL DEFAULT 0,
      workspace_parked INTEGER NOT NULL DEFAULT 0,
      merged TEXT,
      -- When its work last landed (its branch or pull request was merged), and when the
      -- user last wrote to it: landed with nothing written since, it is archived.
      landed_at INTEGER,
      user_at INTEGER,
      -- What its workspace changes against the base (JSON ChangeTotals), as of its last
      -- turn that changed something.
      changes TEXT,
      pull_request TEXT,
      -- The sources it alone reads (JSON ThreadReference[]).
      reference_sources TEXT NOT NULL DEFAULT '[]',
      reference_ended TEXT NOT NULL DEFAULT '[]',
      check_failures INTEGER NOT NULL DEFAULT 0,
      stopped_reason TEXT,
      stopped_by TEXT,
      stopped_at INTEGER,
      reviewed_at INTEGER,
      model TEXT,
      effort TEXT,
      branch_slug TEXT,
      -- For a reviewing thread: the author it reviews.
      review_of TEXT,
      -- For an author: its reviewing thread, the rounds of its latest delivery, whether a
      -- round runs now, and whether that delivery reached the user.
      reviewer_id TEXT,
      review_rounds INTEGER NOT NULL DEFAULT 0,
      reviewing INTEGER NOT NULL DEFAULT 0,
      review_delivered INTEGER NOT NULL DEFAULT 1,
      -- The branch commit the autopilot last left for the user (empty for none), so it does
      -- not try that commit again.
      autopilot_held TEXT,
      auto INTEGER NOT NULL DEFAULT 0,
      -- Set aside until this time, why and by whom; due once that time came.
      aside_until INTEGER,
      aside_reason TEXT,
      aside_by TEXT,
      aside_due INTEGER NOT NULL DEFAULT 0,
      created_at INTEGER NOT NULL,
      updated_at INTEGER NOT NULL,
      -- The event that last changed what the thread view shows, for incremental sync.
      changed_seq INTEGER NOT NULL DEFAULT 0
    );

CREATE TABLE todos (
      conversation_id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL,
      items TEXT NOT NULL,
      updated_at INTEGER NOT NULL
    );

CREATE TABLE transcript (
      id INTEGER PRIMARY KEY AUTOINCREMENT,
      project_id TEXT NOT NULL,
      conversation_id TEXT NOT NULL,
      seq INTEGER NOT NULL,
      kind TEXT NOT NULL,
      ref TEXT,
      payload TEXT,
      woke INTEGER NOT NULL DEFAULT 0
    );

CREATE TABLE used_approvals (
      attention_id TEXT PRIMARY KEY,
      thread_id TEXT NOT NULL
    );

CREATE INDEX artifact_comments_artifact ON artifact_comments (artifact_id, created_at);

CREATE INDEX artifact_feedback_pending ON artifact_feedback (notify, created_at, artifact_id, round)
  WHERE done_at IS NULL;

CREATE INDEX artifacts_project ON artifacts (project_id, updated_at);

CREATE INDEX artifacts_project_updated ON artifacts (project_id, updated_at DESC, id DESC);

CREATE INDEX artifacts_project_created ON artifacts (project_id, created_at DESC, id DESC);

CREATE INDEX artifacts_updated ON artifacts (updated_at DESC, id DESC);

CREATE INDEX artifacts_created ON artifacts (created_at DESC, id DESC);

CREATE INDEX artifacts_title ON artifacts (lower(title), id);

CREATE INDEX attentions_message ON attentions (message_id);

CREATE INDEX attentions_project ON attentions (project_id, closed);

CREATE INDEX attentions_open ON attentions (created_at DESC, id DESC)
  WHERE closed = 0;

CREATE INDEX attentions_conversation_approval ON attentions (conversation_id, created_at)
  WHERE message_id IS NULL AND purpose IS NOT NULL;

CREATE INDEX attention_waiters_thread ON attention_waiters (thread_id, attention_id);

CREATE INDEX conversations_project ON conversations (project_id);

CREATE INDEX conversations_pending ON conversations (pending_since, id)
  WHERE pending_seq > 0 AND turn_id IS NULL;

CREATE INDEX conversations_running ON conversations (id)
  WHERE turn_id IS NOT NULL;

CREATE INDEX conversations_needs_me ON conversations (project_id, id)
  WHERE role = 'thread' AND turn_id IS NULL AND pending_seq = 0
    AND (last_outcome = 'failed' OR (last_outcome IN ('completed', 'cancelled') AND unreported = 1));

CREATE INDEX events_project ON events (project_id, seq);

CREATE INDEX events_project_type_conv_seq ON events (project_id, type, json_extract(data, '$.conversationId'), seq DESC);

CREATE INDEX events_project_conv_seq ON events (project_id, json_extract(data, '$.conversationId'), seq)
  WHERE json_extract(data, '$.conversationId') IS NOT NULL;

CREATE INDEX events_research_steps ON events (project_id, json_extract(data, '$.conversationId'), json_extract(data, '$.toolCallId'), seq)
  WHERE type = 'research.step';

CREATE INDEX files_hash ON files (project_id, sha256);

CREATE INDEX files_sha256 ON files (sha256);

CREATE INDEX files_inline_data ON files (id)
  WHERE length(data) > 0;

CREATE INDEX memories_project ON memories (project_id, created_at);

CREATE INDEX messages_conversation ON messages (conversation_id, id);

CREATE INDEX notices_conversation ON notices (conversation_id, created_at);

CREATE INDEX plan_nodes_project ON plan_nodes (project_id, position);

CREATE INDEX plan_revisions_project ON plan_revisions (project_id, seq);

CREATE INDEX pulse_markers_at ON pulse_markers (at, seq);

CREATE INDEX pulse_markers_project_at ON pulse_markers (project_id, at, seq);

CREATE INDEX pulse_markers_returned ON pulse_markers (project_id, at DESC)
  WHERE kind = 'user_returned';

CREATE INDEX pulse_markers_returned_at ON pulse_markers (at DESC)
  WHERE kind = 'user_returned';

CREATE INDEX pulse_spans_conversation ON pulse_spans (conversation_id, id DESC);

CREATE INDEX pulse_spans_open ON pulse_spans (conversation_id)
  WHERE ended_at IS NULL;

CREATE INDEX pulse_spans_project ON pulse_spans (project_id, ended_at, started_at);

CREATE INDEX pulse_spans_range ON pulse_spans (ended_at, started_at);

CREATE INDEX reviews_thread ON reviews (thread_id, id);

CREATE INDEX search_docs_project ON search_docs (project_id, kind, at);

CREATE INDEX search_docs_kind_at ON search_docs (kind, at DESC);

CREATE INDEX search_dirty_project ON search_dirty (project_id);

CREATE INDEX threads_project ON threads (project_id, id);

CREATE INDEX threads_project_changed ON threads (project_id, changed_seq);

CREATE INDEX threads_aside_due ON threads (project_id, id)
  WHERE coalesce(review_of, '') = '' AND aside_due = 1;

CREATE INDEX threads_aside_pending ON threads (aside_until, id)
  WHERE aside_until IS NOT NULL AND aside_due = 0;

CREATE INDEX threads_ready_review ON threads (project_id, id)
  WHERE coalesce(review_of, '') = '' AND last_report = 'ready' AND stopped_reason IS NULL
    AND reviewing = 0
    AND (reviewed_at IS NULL OR reviewed_at < coalesce(reported_at, 0))
    AND (merged IS NULL OR coalesce(CAST(json_extract(merged, '$.at') AS INTEGER), 0) < coalesce(reported_at, 0))
    AND coalesce(json_extract(pull_request, '$.state'), '') NOT IN ('open', 'closed', 'merged');

CREATE INDEX transcript_conversation ON transcript (conversation_id, id);

CREATE INDEX transcript_wake_seq ON transcript (conversation_id, seq) WHERE woke = 1;
