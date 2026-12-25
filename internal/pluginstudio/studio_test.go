package pluginstudio

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"os"
	"strings"
	"testing"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/internal/statusbar"
	"github.com/daidr/Ariadne/sdk"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == WorkerArg {
		if RunWorker(os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func TestSandbox(t *testing.T) {
	r, err := execute(t.Context(), input{Source: template, Test: true, Metrics: &sdk.StatusBarMetricsContext{TPS: new(16.4)}})
	if err != nil || r.Diagnostic != "" || len(r.Items) != 1 || r.Items[0].Text != "16.4 t/s" || r.Items[0].Tone != "warning" {
		t.Fatalf("template: %+v %v", r, err)
	}
	for _, bad := range []string{`os.execute('x')`, `require('io')`, `ariadne.env('TOKEN')`, `ariadne.http({})`, `ariadne.command({})`, `string.rep('x',100000000)`, `string.format('%999999d',1)`, `'a' .. 'b'`, `{[99999999]=1}`, `render(ctx)`, `(function() while true do end end)()`} {
		src := strings.Replace(template, "(ctx.metrics or {}).tps", bad, 1)
		if _, err := evaluate(input{Source: src, Test: true}); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	for _, bad := range []string{`network = {},`, `models = {},`, `settings = {},`, `notifiers = {},`} {
		if _, err := evaluate(input{Source: strings.Replace(template, "version = 1,", "version = 1, "+bad, 1)}); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, err := evaluate(input{Source: strings.Replace(template, `id = "speed",`, `action = {},`, 1), Test: true}); err == nil {
		t.Error("accepted action")
	}
}

func setup(t *testing.T) *Studio {
	t.Helper()
	repo, err := core.Open(t.Context(), core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	s, err := New(repo.Store.DB(), statusbar.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	s.run = func(_ context.Context, in input) (Result, error) {
		r, e := evaluate(in)
		if e != nil {
			r.Diagnostic = e.Error()
		}
		return r, nil
	}
	return s
}

func publish(t *testing.T, s *Studio, d Draft, restore bool) Draft {
	t.Helper()
	next, msg, err := s.Publish(t.Context(), d, restore)
	if err != nil || msg != "" {
		t.Fatalf("publish %s: %v", msg, err)
	}
	return next
}

func TestPublishAndRestore(t *testing.T) {
	s := setup(t)
	ctx := t.Context()
	d, err := s.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Preview(ctx, d, 10, false); err != nil || len(s.bars.Kinds()) != 0 {
		t.Fatal("preview affected active providers", err)
	}
	first := publish(t, s, d, false)
	if _, err = s.Save(ctx, d, "stale"); err == nil {
		t.Error("stale edit won")
	}
	bar, ok := s.bars.Get(d.ID)
	if !ok {
		t.Fatal("provider not installed")
	}
	render := func(want string) {
		t.Helper()
		items, err := bar.Render(ctx, sdk.StatusBarContext{Metrics: &sdk.StatusBarMetricsContext{TPS: new(10.4)}}, nil)
		if err != nil || len(items) != 1 || items[0].Text != want {
			t.Fatalf("want %s, got %+v %v", want, items, err)
		}
	}
	invalid, _ := s.Save(ctx, first, "invalid Lua")
	if _, msg, err := s.Publish(ctx, invalid, false); msg == "" || err != nil {
		t.Fatal("invalid draft published")
	}
	render("10.4 t/s")
	edit, _ := s.Save(ctx, invalid, strings.Replace(template, "%.1f", "%.2f", 1))
	second := publish(t, s, edit, false)
	render("10.40 t/s")
	restored := publish(t, s, second, true)
	render("10.4 t/s")
	if restored.Source != edit.Source {
		t.Error("lost draft")
	}
	s.Close()
	s2, err := New(s.db, s.bars)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	reloaded, err := s2.Get(d.ID)
	if err != nil || reloaded.Active.Source != template || reloaded.Source != edit.Source || len(s2.bars.Kinds()) != 1 {
		t.Fatal("wrong state after restart")
	}
	if err := s2.Delete(ctx, d.ID, reloaded.Revision); err != nil || len(s2.bars.Kinds()) != 0 {
		t.Fatal("delete failed", err)
	}
}

func TestLateFailureAndRollback(t *testing.T) {
	s := setup(t)
	ctx := t.Context()
	d, _ := s.Create(ctx)
	d = publish(t, s, d, false)
	start, done := make(chan struct{}), make(chan struct{})
	defer close(done)
	original := s.run
	s.run = func(ctx context.Context, in input) (Result, error) {
		if in.Test {
			return original(ctx, in)
		}
		if in.Source == template {
			close(start)
			<-done
		}
		return Result{}, errors.New("failed")
	}
	finished := make(chan struct{})
	go func() { defer close(finished); _, _ = s.render(ctx, d.ID, nil) }()
	<-start
	next, _ := s.Save(ctx, d, template+"\n")
	next = publish(t, s, next, false)
	done <- struct{}{}
	<-finished
	if _, err := s.Read(d.ID, next.Revision); err != nil {
		t.Fatal("old invocation undid newer publish")
	}
	_, _ = s.render(ctx, d.ID, nil)
	after, _ := s.Get(d.ID)
	if after.Active.Source != template || after.Failure == "" || after.Source != next.Source {
		t.Fatalf("rollback: %+v", after)
	}
}

func TestChatOnlyEditsDraft(t *testing.T) {
	s := setup(t)
	ctx := t.Context()
	d, _ := s.Create(ctx)
	changed := strings.Replace(template, "gauge", "bolt", 1)
	provider := sdk.ModelProvider{Stream: func(_ context.Context, _ map[string]any, ask sdk.Request) iter.Seq[sdk.Part] {
		if len(ask.Tools) > 0 || ask.Conversation != "" || ask.Native != nil || len(ask.Messages) != 2 || !strings.Contains(ask.Messages[1].Content, "icon") {
			t.Fatal("unexpected context")
		}
		return func(yield func(sdk.Part) bool) {
			raw, _ := json.Marshal(map[string]string{"reply": "ok", "source": changed})
			if yield(sdk.Part{Type: "text", Text: string(raw)}) {
				yield(sdk.Part{Type: "finish", Reason: "stop"})
			}
		}
	}}
	r, err := s.Chat(ctx, d, "icon", &settings.ResolvedModel{}, provider)
	if err != nil || r.Source != changed || r.Active.Source != "" || len(r.Messages) != 2 {
		t.Fatal("chat did not return a draft", err)
	}
	if _, err := s.Chat(ctx, d, "icon", &settings.ResolvedModel{}, provider); err == nil {
		t.Error("stale chat won")
	}
	if _, err := s.Chat(ctx, r, "password = 'example-secret'", &settings.ResolvedModel{}, provider); err == nil {
		t.Error("secret sent")
	}
}

func TestCommitFailureAndSaturationKeepOldVersion(t *testing.T) {
	s := setup(t)
	ctx := t.Context()
	d, err := s.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d = publish(t, s, d, false)
	newer, err := s.Save(ctx, d, template+"\n")
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := s.Publish(canceled, newer, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected write result: %v", err)
	}
	s.run = func(context.Context, input) (Result, error) { return Result{}, errWorkerBusy }
	if _, err := s.render(ctx, d.ID, nil); !errors.Is(err, errWorkerBusy) {
		t.Fatal("expected back pressure")
	}
	latest, err := s.Read(d.ID, newer.Revision)
	if err != nil || latest.Active.Source != template {
		t.Fatal("lost known good version", err)
	}
}
