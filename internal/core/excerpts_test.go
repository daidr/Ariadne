package core

import (
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMessageExcerpts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	var tick atomic.Int64
	repo, err := Open(ctx, Options{Path: ":memory:", Now: func() time.Time { return time.UnixMilli(tick.Add(1)) }})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	project, err := repo.CreateProject(ctx, new("Excerpts"), ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, NewThread{Title: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	post := func(input MessageInput) MessageView {
		t.Helper()
		m, err := repo.PostMessage(ctx, project.ID, input)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	coord := project.CoordinatorID
	source := post(MessageInput{ConversationID: coord, Author: "coordinator", Content: "First **bold** and [linked](https://example.org) words."})
	edit := func(content string) int64 {
		t.Helper()
		m, err := repo.EditMessage(ctx, source.ID, source.Author, coord, content, "Update")
		if err != nil {
			t.Fatal(err)
		}
		return m.EditedAt.(int64)
	}
	version := edit("Second version")
	edit("Latest version")
	// A selection may outlive both the original and an intermediate edit. No typed
	// message or annotation is required; order and authorship survive event replay.
	quoted := post(MessageInput{ConversationID: coord, Author: "user", Excerpts: []ExcerptInput{
		{MessageID: source.ID, Text: "bold and linked", Offset: 6},
		{MessageID: source.ID, Text: "Second", Note: "  explain this  ", EditedAt: version},
	}})
	if err := repo.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	loaded, err := repo.GetMessage(ctx, quoted.ID)
	if err != nil {
		t.Fatal(err)
	}
	excerpts, _ := loaded.Excerpts.([]any)
	if len(excerpts) != 2 || !reflect.DeepEqual(loaded.Excerpts, quoted.Excerpts) || loaded.Content != "" {
		t.Fatalf("after replay: %+v", loaded)
	}
	first, second := asObject(excerpts[0]), asObject(excerpts[1])
	if first.str("text") != "bold and linked" || first.str("author") != "coordinator" || first.str("conversationId") != coord || first["offset"] != float64(6) || first.str("note") != "" || second["editedAt"] != float64(version) || second.str("note") != "explain this" {
		t.Fatal(excerpts)
	}
	user := post(MessageInput{ConversationID: coord, Author: "user", Content: "My original request"})
	relay := post(MessageInput{ConversationID: thread.ID, Author: "coordinator", Kind: "relay", Content: "not rendered", Cites: []string{quoted.ID, user.ID}})
	cites := relay.Cites.([]any)
	if !reflect.DeepEqual(asObject(cites[0])["excerpts"], loaded.Excerpts) {
		t.Fatalf("lost excerpts in relay: %v", cites)
	}
	reply := post(MessageInput{ConversationID: thread.ID, Author: "user", Content: "this one", Excerpts: []ExcerptInput{{MessageID: relay.ID, CiteID: user.ID, Text: "original request", Note: "my note"}}})
	if asObject(reply.Excerpts.([]any)[0]).str("author") != "user" {
		t.Fatal(reply)
	}
	entries, err := repo.ListTranscript(ctx, coord, TranscriptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	note := asObject(entries[len(entries)-1]["note"])
	if note.str("type") != "user-in-thread" || !reflect.DeepEqual(note["excerpts"], reply.Excerpts) {
		t.Fatalf("missing thread note: %+v", note)
	}

	valid := ExcerptInput{MessageID: user.ID, Text: "original"}
	for name, input := range map[string]MessageInput{
		"other conversation": {ConversationID: thread.ID, Author: "user", Excerpts: []ExcerptInput{valid}},
		"hidden relay text":  {ConversationID: thread.ID, Author: "user", Excerpts: []ExcerptInput{{MessageID: relay.ID, Text: "not rendered"}}},
		"wrong relay bubble": {ConversationID: thread.ID, Author: "user", Excerpts: []ExcerptInput{{MessageID: relay.ID, CiteID: quoted.ID, Text: "original"}}},
		"wrong revision":     {ConversationID: coord, Author: "user", Excerpts: []ExcerptInput{{MessageID: source.ID, Text: "Latest version", EditedAt: version}}},
		"invented passage":   {ConversationID: coord, Author: "user", Excerpts: []ExcerptInput{{MessageID: user.ID, Text: "made up"}}},
		"missing source":     {ConversationID: coord, Author: "user", Excerpts: []ExcerptInput{{MessageID: "msg_unknown", Text: "none"}}},
		"empty passage":      {ConversationID: coord, Author: "user", Excerpts: []ExcerptInput{{MessageID: user.ID, Text: " "}}},
		"oversized note":     {ConversationID: coord, Author: "user", Excerpts: []ExcerptInput{{MessageID: user.ID, Text: "original", Note: strings.Repeat("📌", 2001)}}},
		"too many":           {ConversationID: coord, Author: "user", Excerpts: make([]ExcerptInput, 11)},
		"not a user":         {ConversationID: coord, Author: "coordinator", Excerpts: []ExcerptInput{valid}},
	} {
		if _, err := repo.PostMessage(ctx, project.ID, input); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}
