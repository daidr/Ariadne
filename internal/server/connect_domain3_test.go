package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/files"
	ariadnev1 "github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1"
	"github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1/ariadnev1connect"
	"github.com/daidr/Ariadne/internal/hosting/github"
	"github.com/daidr/Ariadne/internal/transcript"
)

func TestBrowserNoteAttachment(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	project, err := repo.CreateProject(ctx, new("Annotations"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	api, err := New(Options{Repository: repo, Token: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 10, 10)), nil); err != nil {
		t.Fatal(err)
	}
	store := files.Store{Events: repo.Store}
	file, err := store.Save(ctx, project.ID, "image/jpeg", buf.Bytes(), true)
	if err != nil {
		t.Fatal(err)
	}
	h := conversationServiceHandler{api: api}
	note := &ariadnev1.BrowserNote{Url: "https://local.test/orders", Width: 100, Height: 100,
		Rect: &ariadnev1.BrowserNote_Rect{X: 20.25, Y: 0, W: 79.75, H: 25, Tag: "button"}, Note: "Review order\n第二行"}
	req := connect.NewRequest(&ariadnev1.PostMessageRequest{
		ProjectId: project.ID, ConversationId: thread.ID,
		Attachments: []*ariadnev1.AttachmentInput{{FileId: file.ID, Name: "pick.jpg", BrowserNote: note}},
	})
	resp, err := h.PostMessage(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := repo.GetMessage(ctx, resp.Msg.Message.Id)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []*ariadnev1.MessageView{resp.Msg.Message, toProtoMessageView(saved)} {
		if m.Content != "" || len(m.Attachments) != 1 || !proto.Equal(m.Attachments[0].BrowserNote, note) {
			t.Fatalf("annotation was flattened or lost: %v", m)
		}
	}
	rows, err := repo.ListTranscript(ctx, thread.ID, core.TranscriptOptions{ModelContext: true})
	if err != nil {
		t.Fatal(err)
	}
	var entries []transcript.Entry
	for _, row := range rows {
		entries = append(entries, row)
	}
	for _, images := range []bool{true, false} {
		messages := transcript.ToMessages(entries, func(string) string { return "" }, transcript.ChatOptions{Images: images})
		m := messages[len(messages)-1]
		if !strings.Contains(m.Content, "pick.jpg · https://local.test/orders\n<button> x=20 y=0 80×25 / 100×100\nReview order\n第二行") || (len(m.Images) == 1) != images {
			t.Fatalf("incorrect model context: %+v", m)
		}
	}
	note.Rect.W = 100
	if _, err := h.PostMessage(ctx, req); err == nil {
		t.Fatal("accepted out-of-viewport selection")
	}
}

func TestWebAndMessageExcerpts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	project, err := repo.CreateProject(ctx, new("Quotes"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	api, err := New(Options{Repository: repo, Token: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	h := conversationServiceHandler{api: api}
	source, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: thread.ID, Author: "thread", Content: "订单详情"})
	if err != nil {
		t.Fatal(err)
	}
	post := func(id string, items ...*ariadnev1.MessageExcerpt) (*connect.Response[ariadnev1.PostMessageResponse], error) {
		return h.PostMessage(ctx, connect.NewRequest(&ariadnev1.PostMessageRequest{ProjectId: project.ID, ConversationId: id, Excerpts: items}))
	}
	const address = "https://local.test/orders?page=1#details"
	web := &ariadnev1.MessageExcerpt{WebUrl: address, Text: "  网页选区\n第二行  ", Note: " 看这里 ", Author: "coordinator"}
	resp, err := post(thread.ID, &ariadnev1.MessageExcerpt{MessageId: source.ID, Text: "订单"}, web)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := repo.GetMessage(ctx, resp.Msg.Message.Id)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []*ariadnev1.MessageView{resp.Msg.Message, toProtoMessageView(saved)} {
		if m.Content != "" || len(m.Excerpts) != 2 || m.Excerpts[0].MessageId != source.ID || m.Excerpts[1].Author != "web" || m.Excerpts[1].WebUrl != address || m.Excerpts[1].Text != "网页选区\n第二行" || m.Excerpts[1].Note != "看这里" {
			t.Fatalf("incorrect quotes: %v", m)
		}
	}
	context := transcript.ExcerptsText(saved.Excerpts)
	for _, part := range []string{source.ID, address, "网页选区\n第二行", "User annotation: 看这里"} {
		if !strings.Contains(context, part) {
			t.Errorf("missing %q in %s", part, context)
		}
	}
	if _, err := post(project.CoordinatorID, web); err == nil {
		t.Fatal("accepted web selection in coordinator")
	}
	for _, bad := range []*ariadnev1.MessageExcerpt{
		{WebUrl: address, Text: "unverified", MessageId: source.ID},
		{WebUrl: "javascript:alert(1)", Text: "unsafe"},
		{WebUrl: address, Text: "   "},
		{WebUrl: address, Text: "q", Offset: 1},
		{WebUrl: address, Text: "q", Note: strings.Repeat("a", 4001)},
	} {
		if _, err := post(thread.ID, bad); err == nil {
			t.Fatal("accepted invalid web selection")
		}
	}
}

func TestPostMessageWithRenderedExcerpts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	project, err := repo.CreateProject(ctx, new("Fixture"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Updates"})
	if err != nil {
		t.Fatal(err)
	}
	const pr = "https://github.com/daidr/dou-ui/pull/472"
	const issue = "https://github.com/daidr/dou-ui/issues/31"
	if err := repo.SyncPullRequest(ctx, thread.ID, map[string]any{"number": 472, "url": pr, "state": "open"}, nil); err != nil {
		t.Fatal(err)
	}
	source, err := repo.PostMessage(ctx, project.ID, core.MessageInput{
		ConversationID: thread.ID, Author: "thread",
		Content: "今天开始\n发布新版。参见 " + pr + " 的**更新**，处理 " + issue + "。\n\n" +
			"See\n**details** here. Run\n`go test` now.\n\n请在\n**今天**完成。\n\n第一\n步是\n检查\n**版本**。\n\n" +
			"请先看[卡片布局](thread:" + thread.ID + ")，再看 [窄屏验证](thread:" + thread.ID + ") 的结果。",
	})
	if err != nil {
		t.Fatal(err)
	}
	api, err := New(Options{Repository: repo, Token: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	if _, err := api.links.Register(github.Links(github.Options{})); err != nil {
		t.Fatal(err)
	}
	h := conversationServiceHandler{api: api}
	for _, tc := range []struct {
		text    string
		labels  map[string]string
		invalid bool
	}{
		{"今天开始发布新版", nil, false},
		{"See details here", nil, false},
		{"Run go test now", nil, false},
		{"请在 今天完成", nil, false},
		{"第一步是检查 版本", nil, false},
		{"请先看卡片布局，再看 窄屏验证 的结果。", nil, false},
		{"卡片布局", nil, false},
		{"请先看伪造标题，再看 窄屏验证 的结果。", nil, true},
		{"请先看卡片布局，再看窄屏验证的结果。", nil, true},
		{"Seedetails here", nil, true},
		{"Rungo test now", nil, true},
		{"参见 #472 的更新，处理 #31。", map[string]string{pr: "#472", issue: "#31"}, false},
		{"处理 daidr/dou-ui#31", map[string]string{issue: "daidr/dou-ui#31"}, false},
		{"参见 #473 的更新", map[string]string{pr: "#473"}, true},
		{"参见 #31 的更新", map[string]string{issue: "#31"}, true},
		{"处理 #3", map[string]string{issue: "#3"}, true},
		{"处理 daidr/dou-ui#31", map[string]string{issue[:len(issue)-1]: "daidr/dou-ui#3"}, true},
	} {
		resp, err := h.PostMessage(ctx, connect.NewRequest(&ariadnev1.PostMessageRequest{
			ProjectId: project.ID, ConversationId: thread.ID,
			Excerpts: []*ariadnev1.MessageExcerpt{{MessageId: source.ID, Text: tc.text, LinkLabels: tc.labels}},
		}))
		if tc.invalid {
			if err == nil {
				t.Errorf("accepted altered source or label: %+v", tc)
			}
		} else if err != nil || len(resp.Msg.Message.Excerpts) != 1 || resp.Msg.Message.Excerpts[0].Text != tc.text {
			t.Errorf("failed to preserve %q: %v, %v", tc.text, resp, err)
		}
	}
}

func TestDomain3ConnectServices(t *testing.T) {
	t.Parallel()
	now := func() time.Time { return time.UnixMilli(1_800_000_000_000) }
	repo, err := core.Open(t.Context(), core.Options{Path: ":memory:", Now: now})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	seed := []eventstore.NewEvent{
		{ProjectID: "prj_a", Type: "project.created", Data: json.RawMessage(`{"name":"项目","coordinatorId":"crd_a"}`)},
		{ProjectID: "prj_a", Type: "thread.created", Data: json.RawMessage(`{"threadId":"thr_a","title":"讨论串 A"}`)},
		{ProjectID: "prj_a", Type: "thread.created", Data: json.RawMessage(`{"threadId":"thr_b","title":"讨论串 B"}`)},
		{ProjectID: "prj_a", Type: "message.posted", Data: json.RawMessage(`{"conversationId":"thr_a","messageId":"msg_agent","author":"agent","kind":"chat","content":"代理回复"}`)},
		{ProjectID: "prj_a", Type: "message.posted", Data: json.RawMessage(`{"conversationId":"crd_a","messageId":"msg_crd_1","author":"agent","kind":"chat","content":"协调器回复"}`)},
		{ProjectID: "prj_a", Type: "review.requested", Data: json.RawMessage(`{"threadId":"thr_a","reviewerId":"rev_1","round":1,"head":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)},
		{ProjectID: "prj_a", Type: "review.submitted", Data: json.RawMessage(`{"threadId":"thr_a","reviewerId":"rev_1","round":1,"verdict":"changes_requested","summary":"第一轮","comments":[{"path":"a.go","line":10,"quote":"foo","body":"改一下","kind":"issue"}]}`)},
		{ProjectID: "prj_a", Type: "review.requested", Data: json.RawMessage(`{"threadId":"thr_a","reviewerId":"rev_1","round":2,"head":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`)},
		{ProjectID: "prj_a", Type: "review.submitted", Data: json.RawMessage(`{"threadId":"thr_a","reviewerId":"rev_1","round":2,"verdict":"approved","summary":"第二轮","comments":[]}`)},
		{ProjectID: "prj_a", Type: "review.requested", Data: json.RawMessage(`{"threadId":"thr_a","reviewerId":"rev_1","round":3,"head":"cccccccccccccccccccccccccccccccccccccccc"}`)},
		{ProjectID: "prj_a", Type: "review.submitted", Data: json.RawMessage(`{"threadId":"thr_a","reviewerId":"rev_1","round":3,"verdict":"approved","summary":"第三轮","comments":[]}`)},
	}
	if _, err := repo.Store.Append(t.Context(), seed); err != nil {
		t.Fatal(err)
	}

	// Verify P-5 batch lookup returns both threads in one call.
	batch, err := repo.ListThreadsByIDs(t.Context(), []string{"thr_a", "thr_b", "thr_missing", "thr_a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch) != 2 || batch["thr_a"].Title != "讨论串 A" || batch["thr_b"].Title != "讨论串 B" {
		t.Fatalf("unexpected batch lookup result: %+v", batch)
	}

	api, err := New(Options{Repository: repo, Token: "test-token", Now: now})
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	srv := httptest.NewServer(api)
	defer srv.Close()

	authOpt := connect.WithInterceptors(bearerClientInterceptor("test-token"))
	convClient := ariadnev1connect.NewConversationServiceClient(srv.Client(), srv.URL+rpcPrefix, authOpt)
	threadClient := ariadnev1connect.NewThreadServiceClient(srv.Client(), srv.URL+rpcPrefix, authOpt)

	// ConversationService: GetConversation + cursor validation
	badLimit := int32(0)
	if _, err := convClient.GetConversation(t.Context(), connect.NewRequest(&ariadnev1.GetConversationRequest{
		ConversationId: "crd_a",
		Limit:          &badLimit,
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected invalid argument for limit=0, got %v", err)
	}
	badSince := int64(-1)
	if _, err := convClient.GetConversation(t.Context(), connect.NewRequest(&ariadnev1.GetConversationRequest{
		ConversationId: "crd_a",
		Since:          &badSince,
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected invalid argument for since=-1, got %v", err)
	}
	if err := repo.MarkRead(t.Context(), "crd_a", "msg_crd_1"); err != nil {
		t.Fatal(err)
	}
	// Seed an Ask attention on msg_crd_1 and a Todo with Position to verify core.object conversion.
	askMsgID := "msg_crd_1"
	openedAtt, err := repo.OpenAttention(t.Context(), "prj_a", core.AttentionInput{
		MessageID: &askMsgID,
		Block: map[string]any{
			"type":     "choice",
			"question": "选择方案",
			"options": []any{
				map[string]any{"label": "方案 A", "consequence": "更快"},
				map[string]any{"label": "方案 B", "consequence": "更稳"},
			},
			"recommended": 0,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpdateTodo(t.Context(), "prj_a", "crd_a", []core.TodoItem{
		{Label: "检查转换", Status: "doing"},
	}); err != nil {
		t.Fatal(err)
	}
	convResp, err := convClient.GetConversation(t.Context(), connect.NewRequest(&ariadnev1.GetConversationRequest{
		ConversationId: "crd_a",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if convResp.Msg.GetConversation().GetId() != "crd_a" || convResp.Msg.GetReadThrough() != "msg_crd_1" || convResp.Msg.GetLastSeq() == 0 {
		t.Fatalf("unexpected conversation snapshot: %+v", convResp.Msg)
	}
	if len(convResp.Msg.GetMessages()) != 1 {
		t.Fatalf("expected 1 message in crd_a, got %d", len(convResp.Msg.GetMessages()))
	}
	ask := convResp.Msg.GetMessages()[0].GetAsk()
	if ask == nil || ask.GetAttentionId() != openedAtt.ID {
		t.Fatalf("expected MessageView.Ask with attentionId=%q, got %+v", openedAtt.ID, ask)
	}
	choiceBlock := ask.GetBlock().GetChoice()
	if choiceBlock == nil || choiceBlock.GetQuestion() != "选择方案" || len(choiceBlock.GetOptions()) != 2 || choiceBlock.Recommended == nil || *choiceBlock.Recommended != 0 {
		t.Fatalf("unexpected Ask choice block: %+v", ask.GetBlock())
	}
	todoPos := convResp.Msg.GetTodo().GetPosition()
	if todoPos == nil || todoPos.GetAfterMessageId() != "msg_crd_1" || todoPos.GetAt() == 0 {
		t.Fatalf("expected TodoView.Position anchored after msg_crd_1, got %+v", todoPos)
	}
	// Verify AnswerAttention + GetConversation returns the decoded Ask answer.
	if _, err := convClient.AnswerAttention(t.Context(), connect.NewRequest(&ariadnev1.AnswerAttentionRequest{
		AttentionId: openedAtt.ID,
		Answer: &ariadnev1.BlockAnswer{
			Answer: &ariadnev1.BlockAnswer_Choice{
				Choice: &ariadnev1.ChoiceAnswer{Choice: 0},
			},
		},
	})); err != nil {
		t.Fatal(err)
	}
	answeredConv, err := convClient.GetConversation(t.Context(), connect.NewRequest(&ariadnev1.GetConversationRequest{
		ConversationId: "crd_a",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if answeredConv.Msg.GetMessages()[0].GetAsk().GetAnswer().GetChoice() == nil || answeredConv.Msg.GetMessages()[0].GetAsk().GetAnswer().GetChoice().GetChoice() != 0 {
		t.Fatalf("expected answered choice 0, got %+v", answeredConv.Msg.GetMessages()[0].GetAsk())
	}

	// ConversationService: PostMessage with line comments (also sets up P-6 line-comments pagination)
	for _, body := range []string{"评论 1", "评论 2", "评论 3"} {
		postResp, err := convClient.PostMessage(t.Context(), connect.NewRequest(&ariadnev1.PostMessageRequest{
			ProjectId:      "prj_a",
			ConversationId: "thr_a",
			Content:        "",
			Comments: []*ariadnev1.LineComment{{
				Path:  "a.go",
				Line:  12,
				Quote: "line",
				Body:  body,
			}},
		}))
		if err != nil {
			t.Fatal(err)
		}
		if len(postResp.Msg.GetMessage().GetComments()) != 1 {
			t.Fatalf("expected 1 line comment, got %+v", postResp.Msg.GetMessage())
		}
	}

	// D-5: Split AddReaction / RemoveReaction RPCs
	added, err := convClient.AddReaction(t.Context(), connect.NewRequest(&ariadnev1.AddReactionRequest{
		MessageId: "msg_agent",
		Emoji:     " 👍 ",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(added.Msg.GetMessage().GetReactions()) != 1 || added.Msg.GetMessage().GetReactions()[0].GetEmoji() != "👍" {
		t.Fatalf("unexpected reactions after add: %+v", added.Msg.GetMessage().GetReactions())
	}
	removed, err := convClient.RemoveReaction(t.Context(), connect.NewRequest(&ariadnev1.RemoveReactionRequest{
		MessageId: "msg_agent",
		Emoji:     " 👍 ",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(removed.Msg.GetMessage().GetReactions()) != 0 {
		t.Fatalf("expected empty reactions after remove, got %+v", removed.Msg.GetMessage().GetReactions())
	}

	// Memory CRUD RPCs
	if _, err := convClient.UpdateMemory(t.Context(), connect.NewRequest(&ariadnev1.UpdateMemoryRequest{
		ProjectId: "prj_a",
		MemoryId:  "",
		Text:      "空 ID 不应写入",
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected invalid argument for empty memory_id, got %v", err)
	}
	emptyMemCheck, err := convClient.ListMemories(t.Context(), connect.NewRequest(&ariadnev1.ListMemoriesRequest{ProjectId: "prj_a"}))
	if err != nil || len(emptyMemCheck.Msg.GetMemories()) != 0 {
		t.Fatalf("empty memory_id must not persist any record: %+v err=%v", emptyMemCheck, err)
	}
	createdMem, err := convClient.CreateMemory(t.Context(), connect.NewRequest(&ariadnev1.CreateMemoryRequest{
		ProjectId: "prj_a",
		Text:      "常用规则",
	}))
	if err != nil {
		t.Fatal(err)
	}
	memID := createdMem.Msg.GetMemory().GetId()
	updatedMem, err := convClient.UpdateMemory(t.Context(), connect.NewRequest(&ariadnev1.UpdateMemoryRequest{
		ProjectId: "prj_a",
		MemoryId:  memID,
		Text:      "更新后的规则",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if updatedMem.Msg.GetMemory().GetText() != "更新后的规则" {
		t.Fatalf("unexpected updated memory: %+v", updatedMem.Msg.GetMemory())
	}
	listMem, err := convClient.ListMemories(t.Context(), connect.NewRequest(&ariadnev1.ListMemoriesRequest{ProjectId: "prj_a"}))
	if err != nil || len(listMem.Msg.GetMemories()) != 1 {
		t.Fatalf("unexpected memories list: %+v err=%v", listMem, err)
	}
	if _, err := convClient.DeleteMemory(t.Context(), connect.NewRequest(&ariadnev1.DeleteMemoryRequest{
		ProjectId: "prj_a",
		MemoryId:  memID,
	})); err != nil {
		t.Fatal(err)
	}

	// MarkRead, NoteReturn, StopTurn, RetryTurn
	if _, err := convClient.MarkRead(t.Context(), connect.NewRequest(&ariadnev1.MarkReadRequest{
		ConversationId: "thr_a",
		UpTo:           "msg_agent",
	})); err != nil {
		t.Fatal(err)
	}
	if _, err := convClient.NoteReturn(t.Context(), connect.NewRequest(&ariadnev1.NoteReturnRequest{
		ProjectId: "prj_a",
		Away:      600000,
	})); err != nil {
		t.Fatal(err)
	}
	stopResp, err := convClient.StopTurn(t.Context(), connect.NewRequest(&ariadnev1.StopTurnRequest{ConversationId: "crd_a"}))
	if err != nil || stopResp.Msg.GetStopped() {
		t.Fatalf("unexpected stop turn: %+v err=%v", stopResp, err)
	}
	if _, err := convClient.RetryTurn(t.Context(), connect.NewRequest(&ariadnev1.RetryTurnRequest{ConversationId: "crd_a"})); err != nil {
		t.Fatal(err)
	}

	// P-6: ListReviews pagination
	reviewLimit := int32(2)
	page1, err := threadClient.ListReviews(t.Context(), connect.NewRequest(&ariadnev1.ListReviewsRequest{
		ThreadId: "thr_a",
		Limit:    &reviewLimit,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(page1.Msg.GetRounds()) != 2 || !page1.Msg.GetHasMore() || page1.Msg.NextBeforeId == nil {
		t.Fatalf("unexpected reviews page 1: %+v", page1.Msg)
	}
	if page1.Msg.GetRounds()[0].GetRound() != 2 || page1.Msg.GetRounds()[1].GetRound() != 3 {
		t.Fatalf("expected rounds [2, 3], got [%d, %d]", page1.Msg.GetRounds()[0].GetRound(), page1.Msg.GetRounds()[1].GetRound())
	}
	page2, err := threadClient.ListReviews(t.Context(), connect.NewRequest(&ariadnev1.ListReviewsRequest{
		ThreadId: "thr_a",
		BeforeId: page1.Msg.NextBeforeId,
		Limit:    &reviewLimit,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Msg.GetRounds()) != 1 || page2.Msg.GetHasMore() || page2.Msg.GetRounds()[0].GetRound() != 1 {
		t.Fatalf("unexpected reviews page 2: %+v", page2.Msg)
	}

	// P-6: ListLineComments pagination
	commentLimit := int32(2)
	cPage1, err := threadClient.ListLineComments(t.Context(), connect.NewRequest(&ariadnev1.ListLineCommentsRequest{
		ThreadId: "thr_a",
		Limit:    &commentLimit,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(cPage1.Msg.GetComments()) != 2 || !cPage1.Msg.GetHasMore() || cPage1.Msg.NextBeforeMessageId == nil {
		t.Fatalf("unexpected line comments page 1: %+v", cPage1.Msg)
	}
	if cPage1.Msg.GetComments()[0].GetBody() != "评论 2" || cPage1.Msg.GetComments()[1].GetBody() != "评论 3" {
		t.Fatalf("unexpected line comments page 1 bodies: %+v", cPage1.Msg.GetComments())
	}
	cPage2, err := threadClient.ListLineComments(t.Context(), connect.NewRequest(&ariadnev1.ListLineCommentsRequest{
		ThreadId:        "thr_a",
		BeforeMessageId: cPage1.Msg.NextBeforeMessageId,
		Limit:           &commentLimit,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(cPage2.Msg.GetComments()) != 1 || cPage2.Msg.GetHasMore() || cPage2.Msg.GetComments()[0].GetBody() != "评论 1" {
		t.Fatalf("unexpected line comments page 2: %+v", cPage2.Msg)
	}

	// Thread lifecycle RPCs: ResumeThread on stopped thread and CompleteThread on ready thread
	if _, err := repo.StopThread(t.Context(), "thr_a", "暂停测试", "user"); err != nil {
		t.Fatal(err)
	}
	resumed, err := threadClient.ResumeThread(t.Context(), connect.NewRequest(&ariadnev1.ResumeThreadRequest{ThreadId: "thr_a"}))
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Msg.GetThread().GetStopped() != nil {
		t.Fatalf("expected stopped cleared after resume, got %+v", resumed.Msg.GetThread().GetStopped())
	}
	if _, err := repo.ReportThread(t.Context(), "thr_b", core.ThreadReport{Kind: "ready", Headline: "ready headline", Summary: "ready summary"}, nil, core.ReviewOptions{}); err != nil {
		t.Fatal(err)
	}
	completed, err := threadClient.CompleteThread(t.Context(), connect.NewRequest(&ariadnev1.CompleteThreadRequest{ThreadId: "thr_b"}))
	if err != nil {
		t.Fatal(err)
	}
	if completed.Msg.GetThread().GetStage() != "done" {
		t.Fatalf("expected done stage, got %s", completed.Msg.GetThread().GetStage())
	}
	reopened, err := threadClient.ReopenThread(t.Context(), connect.NewRequest(&ariadnev1.ReopenThreadRequest{ThreadId: "thr_b"}))
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Msg.GetThread().GetStage() != "idle" || reopened.Msg.GetThread().GetLastReport() != "idle" {
		t.Fatalf("expected idle stage and report after reopen, got stage=%s report=%s", reopened.Msg.GetThread().GetStage(), reopened.Msg.GetThread().GetLastReport())
	}
}

func TestImageNotes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:", BlobsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	project, err := repo.CreateProject(ctx, new("Annotations"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	api, err := New(Options{Repository: repo, Token: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 240, 160)), nil); err != nil {
		t.Fatal(err)
	}
	store := files.Store{Events: repo.Store}
	file, err := store.Save(ctx, project.ID, "image/jpeg", buf.Bytes(), true)
	if err != nil {
		t.Fatal(err)
	}
	h := conversationServiceHandler{api: api}
	notes := []*ariadnev1.ImageNote{{X: .5, Y: .5, Note: "point"}, {X: .1, Y: .1, W: .25, H: .2}}
	a := &ariadnev1.AttachmentInput{FileId: file.ID, Name: "panel.jpg", ImageNotes: notes}
	req := connect.NewRequest(&ariadnev1.PostMessageRequest{ProjectId: project.ID, ConversationId: thread.ID, Attachments: []*ariadnev1.AttachmentInput{a}})
	// Neither preparation failure nor a late transactional failure may leave a file.
	candidate, err := h.prepareMarkedImage(ctx, project.ID, file.ID, []core.ImageNote{{X: .5, Y: .5, Note: "point"}, {X: .1, Y: .1, W: .25, H: .2}})
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []*ariadnev1.AttachmentInput{
		{FileId: file.ID, ImageNotes: []*ariadnev1.ImageNote{{X: -1}}},
		{FileId: "missing"},
	} {
		req.Msg.Attachments = []*ariadnev1.AttachmentInput{a, invalid}
		if _, err := h.PostMessage(ctx, req); err == nil {
			t.Fatal("accepted invalid attachment")
		}
		var count int
		if err := repo.Store.DB().QueryRowContext(ctx, "SELECT count(*) FROM files WHERE project_id=?", project.ID).Scan(&count); err != nil || count != 1 {
			t.Fatalf("file count after failed send = %d: %v", count, err)
		}
		if _, err := os.Stat(files.BlobPath(repo.Store.BlobsDir(), candidate.Digest)); !os.IsNotExist(err) {
			t.Fatalf("marked image left on disk: %v", err)
		}
	}
	req.Msg.Attachments = []*ariadnev1.AttachmentInput{a}
	resp, err := h.PostMessage(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := repo.GetMessage(ctx, resp.Msg.Message.Id)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []*ariadnev1.MessageView{resp.Msg.Message, toProtoMessageView(saved)} {
		if len(m.Attachments) != 1 || m.Attachments[0].FileId != file.ID || len(m.Attachments[0].ImageNotes) != 2 || !proto.Equal(m.Attachments[0].ImageNotes[0], notes[0]) || !proto.Equal(m.Attachments[0].ImageNotes[1], notes[1]) {
			t.Fatalf("lost original or notes: %v", m)
		}
	}
	rows, err := repo.ListTranscript(ctx, thread.ID, core.TranscriptOptions{ModelContext: true})
	if err != nil {
		t.Fatal(err)
	}
	var entries []transcript.Entry
	for _, row := range rows {
		entries = append(entries, row)
	}
	messages := transcript.ToMessages(entries, func(string) string { return "" }, transcript.ChatOptions{Images: true})
	m := messages[len(messages)-1]
	if !strings.Contains(m.Content, "#1 x=0.50000 y=0.50000 point") || !strings.Contains(m.Content, "#2 x=0.10000 y=0.10000 width=0.25000 height=0.20000") || len(m.Images) != 1 || m.Images[0].FileID == file.ID {
		t.Fatalf("model projection: %+v", m)
	}
	// A failed attempt reusing the committed blob must not remove it.
	req.Msg.Attachments = append(req.Msg.Attachments, &ariadnev1.AttachmentInput{FileId: "missing"})
	if _, err := h.PostMessage(ctx, req); err == nil {
		t.Fatal("expected rollback")
	}
	req.Msg.Attachments = req.Msg.Attachments[:1]
	marked, err := store.Read(ctx, m.Images[0].FileID)
	if err != nil {
		t.Fatal(err)
	}
	decoded, _, err := image.Decode(bytes.NewReader(marked.Data))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []image.Point{{125, 80}, {24, 32}} {
		r, g, _, _ := decoded.At(p.X, p.Y).RGBA()
		if r <= g {
			t.Errorf("missing marker at %v", p)
		}
	}
	for _, invalid := range []*ariadnev1.ImageNote{{X: -1}, {X: .5, W: .6, H: .1}, {H: .1}, {Note: strings.Repeat("a", 4001)}} {
		a.ImageNotes = []*ariadnev1.ImageNote{invalid}
		if _, err := h.PostMessage(ctx, req); err == nil {
			t.Errorf("accepted %v", invalid)
		}
	}
}
