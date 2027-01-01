package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/files"
	"github.com/daidr/Ariadne/internal/textutil"
)

const maxCommentQuote = 1000
const maxCommentBody = 4000

var inlineDataURL = regexp.MustCompile(`(?s)^data:([\w/+.-]+);base64,(.*)$`)

// Node's base64 decoder accepts whitespace, URL-safe characters, and missing
// padding. Preserve those existing inputs when moving an image into files.
func inlineBase64(input string) []byte {
	var clean strings.Builder
	for _, char := range input {
		if char == '=' {
			break
		}
		if char == '-' {
			char = '+'
		}
		if char == '_' {
			char = '/'
		}
		if char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '+' || char == '/' {
			clean.WriteRune(char)
		}
	}
	value := clean.String()
	if len(value)%4 == 1 {
		value = value[:len(value)-1]
	}
	data, _ := base64.RawStdEncoding.DecodeString(value)
	return data
}

type preparedArtifactImage struct {
	data     object
	prepared files.Prepared
	err      error
}

type preparedArtifactImages struct {
	board  object
	images []preparedArtifactImage
}

// prepareArtifactImages decodes inline base64 images and hashes them before
// entering a SQLite write transaction so heavy CPU work does not hold writeMu.
func prepareArtifactImages(kind, content string) *preparedArtifactImages {
	if (kind != "" && kind != "whiteboard") || utf16Length(content) > maxArtifactJSON*8 || !strings.Contains(content, `"data:`) {
		return nil
	}
	var board object
	if json.Unmarshal([]byte(content), &board) != nil || board == nil {
		return nil
	}
	nodes, ok := board["nodes"].([]any)
	if !ok {
		return nil
	}
	var images []preparedArtifactImage
	for _, raw := range nodes {
		node := asObject(raw)
		if node.str("type") != "image" {
			continue
		}
		data := node.obj("data")
		match := inlineDataURL.FindStringSubmatch(data.str("src"))
		if match == nil {
			continue
		}
		prepared, err := files.Prepare(match[1], inlineBase64(match[2]), false)
		images = append(images, preparedArtifactImage{data: data, prepared: prepared, err: err})
	}
	if len(images) == 0 {
		return nil
	}
	return &preparedArtifactImages{board: board, images: images}
}

func (repo *Repository) stageArtifactImages(ctx context.Context, pre *preparedArtifactImages) (func(committed bool), error) {
	if pre == nil || len(pre.images) == 0 || repo.Store.BlobsDir() == "" {
		return func(bool) {}, nil
	}
	prepared := make([]*files.Prepared, 0, len(pre.images))
	for i := range pre.images {
		if pre.images[i].err != nil {
			return func(bool) {}, nil
		}
		prepared = append(prepared, &pre.images[i].prepared)
	}
	return repo.stagePreparedFiles(ctx, prepared)
}

// Stage outside SQLite, pin through commit, and on failure only prune blobs
// created by this attempt which still have no references or other pins.
func (repo *Repository) stagePreparedFiles(ctx context.Context, prepared []*files.Prepared) (func(bool), error) {
	store := files.Store{Events: repo.Store}
	unpins := make([]func(), 0, len(prepared))
	var createdDigests []string
	finish := func(committed bool) {
		for _, fn := range unpins {
			fn()
		}
		if !committed && len(createdDigests) > 0 {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			_ = store.PruneCandidateBlobs(cleanupCtx, createdDigests, repo.backupsDir())
			cancel()
		}
	}
	for _, p := range prepared {
		unpin, err := store.Stage(p)
		if err != nil {
			finish(false)
			return nil, err
		}
		unpins = append(unpins, unpin)
		if p.StagedCreated() {
			createdDigests = append(createdDigests, p.Digest)
		}
	}
	return finish, nil
}

func (repo *Repository) storeArtifactImages(ctx context.Context, tx *eventstore.Transaction, projectID, kind, content string, pre *preparedArtifactImages) (string, error) {
	if kind != "whiteboard" {
		return content, nil
	}
	if pre == nil {
		return content, nil
	}
	store := files.Store{Events: repo.Store, Now: func() time.Time { return time.UnixMilli(repo.Reader.now()) }}
	for _, img := range pre.images {
		if img.err != nil {
			return "", img.err
		}
		file, err := store.SavePreparedTx(ctx, tx, projectID, img.prepared)
		if err != nil {
			return "", err
		}
		img.data["src"] = file.URL
	}
	return encoded(pre.board), nil
}

type NewArtifact struct {
	Kind    string  `json:"kind"`
	Title   string  `json:"title"`
	NodeID  *string `json:"nodeId"`
	Author  string  `json:"author"`
	Content string  `json:"content"`
}

func (repo *Repository) CreateArtifact(ctx context.Context, projectID string, input NewArtifact) (result ArtifactView, err error) {
	preparedImages := prepareArtifactImages(input.Kind, input.Content)
	if preparedImages != nil && repo.Store.BlobsDir() != "" {
		var exists int
		if qErr := repo.Store.DB().QueryRowContext(ctx, "SELECT 1 FROM projects WHERE id = ?", projectID).Scan(&exists); qErr == nil {
			finishStage, stageErr := repo.stageArtifactImages(ctx, preparedImages)
			if stageErr != nil {
				return ArtifactView{}, stageErr
			}
			defer func() { finishStage(err == nil) }()
		}
	}
	err = repo.Store.Within(ctx, func(tx *eventstore.Transaction) error {
		w := &projectionWriter{ctx: ctx, tx: tx.SQL()}
		project := w.one("SELECT id FROM projects WHERE id = ?", projectID)
		if w.err != nil {
			return w.err
		}
		if project == nil {
			return domainerr.NotFound(projectID)
		}
		title := textutil.Trim(input.Title)
		if title == "" {
			return badInput("title")
		}
		content, err := repo.storeArtifactImages(ctx, tx, projectID, input.Kind, input.Content, preparedImages)
		if err != nil {
			return err
		}
		if err := checkArtifactContent(input.Kind, content); err != nil {
			return err
		}
		if input.NodeID != nil && *input.NodeID != "" {
			node := w.one("SELECT id FROM plan_nodes WHERE project_id = ? AND id = ?", projectID, *input.NodeID)
			if w.err != nil {
				return w.err
			}
			if node == nil {
				return domainerr.NotFound(*input.NodeID)
			}
		}
		id, err := newID("art")
		if err != nil {
			return err
		}
		data := object{"artifactId": id, "kind": input.Kind, "title": title, "nodeId": input.NodeID, "author": input.Author, "content": content}
		if err := appendChanges(tx, projectID, []change{{"artifact.created", data}}); err != nil {
			return err
		}
		result, err = getArtifact(ctx, tx.SQL(), id, nil)
		return err
	})
	return
}
func artifactListener(w *projectionWriter, artifactID string) any {
	row := w.one("SELECT project_id, last_agent FROM artifacts WHERE id = ?", artifactID)
	if row == nil {
		return nil
	}
	coordinator := w.one("SELECT coordinator_id FROM projects WHERE id = ?", row.text("project_id")).text("coordinator_id")
	lastAgent := row.text("last_agent")
	if lastAgent == "" || lastAgent == coordinator {
		return coordinator
	}
	thread := w.one("SELECT stopped_at FROM threads WHERE id = ?", lastAgent)
	if thread != nil && !thread.present("stopped_at") {
		return lastAgent
	}
	return coordinator
}

type ArtifactRevision struct {
	Title        *string           `json:"title"`
	Content      string            `json:"content"`
	Author       string            `json:"author"`
	Reason       string            `json:"reason"`
	BaseVersion  *int64            `json:"baseVersion"`
	Quotes       map[string]string `json:"quotes"`
	Shared       bool              `json:"shared"`
	SharedState  []byte            `json:"-"`
	BoardComment map[string]any    `json:"-"`
	WriterName   string            `json:"-"`
}

func (repo *Repository) ReviseArtifact(ctx context.Context, id string, input ArtifactRevision) (result ArtifactView, err error) {
	preparedImages := prepareArtifactImages("", input.Content)
	if preparedImages != nil && input.SharedState == nil && repo.Store.BlobsDir() != "" {
		var kind string
		if qErr := repo.Store.DB().QueryRowContext(ctx, "SELECT kind FROM artifacts WHERE id = ?", id).Scan(&kind); qErr == nil && kind == "whiteboard" {
			finishStage, stageErr := repo.stageArtifactImages(ctx, preparedImages)
			if stageErr != nil {
				return ArtifactView{}, stageErr
			}
			defer func() { finishStage(err == nil) }()
		}
	}
	err = repo.Store.Within(ctx, func(tx *eventstore.Transaction) error {
		current, err := getArtifact(ctx, tx.SQL(), id, nil)
		if err != nil {
			return err
		}
		if input.BaseVersion != nil && *input.BaseVersion != current.Version {
			return domainerr.New("error.artifactConflict", map[string]any{"version": current.Version})
		}
		if input.SharedState != nil && (!input.Shared || input.BaseVersion == nil || len(input.SharedState) > 32<<20) {
			return badInput("sharedState")
		}
		saveState := func(version int64) error {
			if input.SharedState == nil {
				return nil
			}
			return writeSharedState(ctx, tx, current.ProjectID, id, SharedState{Version: version, State: input.SharedState}, repo.Reader.now())
		}
		title := current.Title
		if input.Title != nil {
			if clean := textutil.Trim(*input.Title); clean != "" {
				title = clean
			}
		}
		content, err := repo.storeArtifactImages(ctx, tx, current.ProjectID, current.Kind, input.Content, preparedImages)
		if err != nil {
			return err
		}
		if err := checkArtifactContent(current.Kind, content); err != nil {
			return err
		}
		if input.SharedState != nil && content != input.Content {
			return badInput("sharedState contains unmaterialized images")
		}
		comments, err := artifactComments(ctx, tx.SQL(), id)
		if err != nil {
			return err
		}
		quotes := object{}
		for _, thread := range comments {
			if given, ok := input.Quotes[thread.str("id")]; ok {
				quote := utf16Slice(given, 0, maxCommentQuote)
				if quote != "" && quote != thread.str("quote") {
					quotes[thread.str("id")] = quote
				}
			}
		}
		if title == current.Title && content == current.Content {
			result = current
			return saveState(current.Version)
		}
		data := object{"artifactId": id, "version": current.Version + 1, "title": title, "content": content, "author": input.Author, "reason": input.Reason}
		if input.Author == "user" && !input.Shared {
			w := &projectionWriter{ctx: ctx, tx: tx.SQL()}
			data["notify"] = artifactListener(w, id)
			if w.err != nil {
				return w.err
			}
			data["diff"] = nil
			if current.Kind == "document" {
				data["diff"] = LineDiff(current.Content, content, 4000)
			}
		}
		if len(quotes) > 0 {
			data["quotes"] = quotes
		}
		changes := []change{{"artifact.revised", data}}
		if input.BoardComment != nil {
			action := object(input.BoardComment)
			if current.Kind != "whiteboard" || action.str("type") != "create" {
				return badInput("anchor")
			}
			w := &projectionWriter{ctx: ctx, tx: tx.SQL()}
			if w.one("SELECT id FROM artifact_comments WHERE id = ?", action.str("threadId")) != nil {
				return badInput("threadId")
			}
			if w.err != nil {
				return w.err
			}
			checked, err := checkedComment(current.Kind, input.Author, action, nil)
			if err != nil {
				return err
			}
			changes = append(changes, change{"artifact.commented", object{"artifactId": id, "by": input.Author, "action": checked, "notify": nil}})
		}
		if err := appendChanges(tx, current.ProjectID, changes); err != nil {
			return err
		}
		if err := saveState(current.Version + 1); err != nil {
			return err
		}
		result, err = getArtifact(ctx, tx.SQL(), id, nil)
		return err
	})
	return
}
