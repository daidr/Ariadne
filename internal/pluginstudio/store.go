package pluginstudio

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/statusbar"
	"github.com/daidr/Ariadne/sdk"
	"github.com/google/uuid"
)

//go:embed template.lua
var template string

type Message struct{ Role, Text string }
type version struct{ Source, Name, Generation string }
type Draft struct {
	ID, Revision, Source string
	DraftName            string
	Active, Previous     version
	Messages             []Message
	Failure              string
}

func (d Draft) Name() string {
	if d.Active.Name != "" {
		return d.Active.Name
	}
	if d.DraftName != "" {
		return d.DraftName
	}
	return "生成速度"
}

func (d Draft) CanRestore() bool { return d.Active.Source != "" }

// Studio owns the generated IDs, independent of any Lua-provided id or kind.
// No client can supply a path, a published version, or another plugin's settings.
type Studio struct {
	closed bool
	cache  map[string]renderCache
	mu     sync.Mutex
	db     *sql.DB
	bars   *statusbar.Registry
	drafts map[string]Draft
	remove map[string]func()
	run    func(context.Context, input) (Result, error)
}

// Pure scripts with identical metrics have identical results. Keep one
// bounded entry per installed item, not a cache of conversations or events.
type renderCache struct {
	metrics []byte
	items   []sdk.StatusBarItem
}

func New(db *sql.DB, bars *statusbar.Registry) (*Studio, error) {
	s := &Studio{cache: map[string]renderCache{}, db: db, bars: bars, drafts: map[string]Draft{}, remove: map[string]func(){}, run: execute}
	rows, err := db.Query(`SELECT id,state FROM plugin_drafts ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		var d Draft
		if err := json.Unmarshal(data, &d); err != nil || d.ID != id {
			return nil, errors.New("invalid plugin draft record")
		}
		s.drafts[id] = d
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, d := range s.List() {
		if d.Active.Source != "" {
			s.mu.Lock()
			if err := s.register(d); err != nil {
				// An installed path provider may already own this kind. Do not
				// replace it or prevent the rest of the application from starting.
				d.Active = version{}
				d.Failure = err.Error()
				s.drafts[d.ID] = d
			}
			s.mu.Unlock()
		}
	}
	return s, nil
}

func (s *Studio) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for id, remove := range s.remove {
		remove()
		delete(s.remove, id)
	}
}

func (s *Studio) List() []Draft {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]Draft, 0, len(s.drafts))
	for _, d := range s.drafts {
		list = append(list, d)
	}
	slices.SortFunc(list, func(a, b Draft) int { return strings.Compare(a.ID, b.ID) })
	return list
}

func (s *Studio) Create(ctx context.Context) (Draft, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.drafts) >= 32 {
		return Draft{}, domainerr.New("plugins.limit", nil)
	}
	d := Draft{ID: "web-" + uuid.NewString(), Source: template, Revision: uuid.NewString()}
	data, _ := json.Marshal(d)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO plugin_drafts(id,state) VALUES(?,?)`, d.ID, string(data)); err != nil {
		return Draft{}, err
	}
	s.drafts[d.ID] = d
	return d, nil
}

func (s *Studio) Get(id string) (Draft, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.drafts[id]
	if !ok {
		return Draft{}, domainerr.NotFound(id)
	}
	return d, nil
}

func conflict() error { return domainerr.New("plugins.conflict", nil) }
func (s *Studio) Read(id, revision string) (Draft, error) {
	d, err := s.Get(id)
	if err != nil {
		return Draft{}, err
	}
	if d.Revision != revision {
		return Draft{}, conflict()
	}
	return d, nil
}

func (s *Studio) Delete(ctx context.Context, id, revision string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d, ok := s.drafts[id]; !ok || d.Revision != revision {
		return conflict()
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM plugin_drafts WHERE id=?`, id); err != nil {
		return err
	}
	delete(s.drafts, id)
	delete(s.cache, id)
	if remove := s.remove[id]; remove != nil {
		remove()
		delete(s.remove, id)
	}
	return nil
}

func (s *Studio) Save(ctx context.Context, d Draft, source string, chat ...Message) (Draft, error) {
	if len(source) > MaxSource {
		return Draft{}, domainerr.New("plugins.tooLarge", nil)
	}
	d.Source = source
	if len(chat) > 0 {
		d.Messages = append(slices.Clone(d.Messages), chat...)
		if len(d.Messages) > 24 {
			d.Messages = slices.Clone(d.Messages[len(d.Messages)-24:])
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.commit(ctx, d)
}

func (s *Studio) Preview(ctx context.Context, d Draft, speed float64, active bool) (Result, error) {
	source := d.Source
	if active {
		source = d.Active.Source
	}
	result, err := s.run(ctx, input{Source: source, Metrics: &sdk.StatusBarMetricsContext{TPS: &speed}, Test: !active})
	if err == nil && !active && result.Diagnostic == "" && result.Name != d.Name() && d.Active.Source == "" {
		// Keep unpublished drafts distinguishable in the list. This name is
		// derived metadata: a late preview must not change the editing revision.
		s.mu.Lock()
		defer s.mu.Unlock()
		if current := s.drafts[d.ID]; current.Revision == d.Revision && current.Name() != result.Name {
			current.DraftName = result.Name
			data, _ := json.Marshal(current)
			if _, err = s.db.ExecContext(ctx, "UPDATE plugin_drafts SET state=? WHERE id=?", string(data), current.ID); err == nil {
				s.drafts[d.ID] = current
			}
		}
	}
	return result, err
}

func (s *Studio) Publish(ctx context.Context, d Draft, restore bool) (Draft, string, error) {
	source := d.Source
	if restore {
		if !d.CanRestore() {
			return Draft{}, "", conflict()
		}
		source = d.Previous.Source
	}
	// Always validate exactly the stored revision, even if a client skips preview.
	var next version
	if !restore || source != "" {
		r, err := s.run(ctx, input{Source: source, Metrics: &sdk.StatusBarMetricsContext{TPS: new(16.4)}, Test: true})
		if err != nil {
			return Draft{}, "", err
		}
		if r.Diagnostic != "" {
			return d, r.Diagnostic, nil
		}
		next = version{source, r.Name, uuid.NewString()}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.drafts[d.ID]; !ok || old.Revision != d.Revision {
		return Draft{}, "", conflict()
	}
	if next.Source == d.Active.Source {
		return d, "", nil
	}
	d.Active, d.Previous, d.Failure = next, d.Active, ""
	result, err := s.commit(ctx, d)
	return result, "", err
}

// Called with mu held. Even on the initial registration, renderers cannot see
// an uncommitted version. A failed write leaves any existing provider intact.
func (s *Studio) commit(ctx context.Context, d Draft) (Draft, error) {
	old, ok := s.drafts[d.ID]
	if s.closed || !ok || old.Revision != d.Revision {
		return Draft{}, conflict()
	}
	d.DraftName = old.DraftName
	if old.Active.Source != "" && d.Active.Source == "" {
		d.DraftName = old.Active.Name
	}
	changed := old.Active.Generation != d.Active.Generation
	installing := changed && d.Active.Source != "" && s.remove[d.ID] == nil
	if installing {
		if err := s.register(d); err != nil {
			return Draft{}, err
		}
	}
	d.Revision = uuid.NewString()
	data, _ := json.Marshal(d)
	if _, err := s.db.ExecContext(ctx, `UPDATE plugin_drafts SET state=? WHERE id=?`, string(data), d.ID); err != nil {
		if installing {
			s.remove[d.ID]()
			delete(s.remove, d.ID)
		}
		return Draft{}, err
	}
	s.drafts[d.ID] = d
	if changed {
		delete(s.cache, d.ID)
	}
	if changed && !installing {
		if d.Active.Source == "" {
			s.remove[d.ID]()
			delete(s.remove, d.ID)
		} else {
			s.bars.RefreshTitle(d.ID, sdk.LocalizedText{"zh-CN": d.Name()})
		}
	}
	return d, nil
}

func (s *Studio) register(d Draft) error {
	id := d.ID
	remove, err := s.bars.Register(sdk.StatusBarProvider{Kind: id, Title: sdk.LocalizedText{"zh-CN": d.Name()}, Render: func(ctx context.Context, in sdk.StatusBarContext, _ map[string]any) ([]sdk.StatusBarItem, error) {
		return s.render(ctx, id, in.Metrics)
	}})
	if err == nil {
		s.remove[id] = remove
	}
	return err
}

func (s *Studio) render(ctx context.Context, id string, metrics *sdk.StatusBarMetricsContext) ([]sdk.StatusBarItem, error) {
	s.mu.Lock()
	d := s.drafts[id]
	cached, ok := s.cache[id]
	closed := s.closed
	s.mu.Unlock()
	if closed || d.Active.Source == "" {
		return nil, nil
	}
	metricKey, err := json.Marshal(metrics)
	if err != nil {
		return nil, err
	}
	if ok && bytes.Equal(cached.metrics, metricKey) {
		return slices.Clone(cached.items), nil
	}
	r, err := s.run(ctx, input{Source: d.Active.Source, Metrics: metrics})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, errWorkerBusy) {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.drafts[id]
	// A late result may not undo a subsequent publish or overwrite newer edits.
	if s.closed || current.Active.Generation != d.Active.Generation {
		return nil, nil
	}
	if err == nil && r.Diagnostic == "" {
		s.cache[id] = renderCache{metrics: metricKey, items: slices.Clone(r.Items)}
		return r.Items, nil
	}
	if err == nil {
		err = errors.New(r.Diagnostic)
	}
	current.Active, current.Previous, current.Failure = current.Previous, version{}, err.Error()
	if _, saveErr := s.commit(ctx, current); saveErr != nil {
		return nil, saveErr
	}
	return nil, err
}
