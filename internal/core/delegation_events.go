package core

import (
	"encoding/json"

	"github.com/daidr/Ariadne/internal/eventstore"
)

func delegationMessage(id, conversation string) change {
	return change{"message.posted", object{"messageId": id, "conversationId": conversation, "author": "coordinator", "kind": "chat", "content": ""}}
}

// Both projects share one writer. Append the sender's state and the peer's
// projection in the same transaction, including durable transcript cursors.
// Each event can be replayed without looking up the other project's events.
func (d *delegationRecord) save(tx *eventstore.Transaction) error {
	d.Revision++
	source := object{"id": d.ID, "targetId": d.TargetID, "task": d.Task, "threadId": d.ThreadID, "snapshot": encoded(d)}
	if d.TargetMessage != "" {
		source["messageId"] = d.SourceMessage
		if d.ended() {
			source["blocks"] = []object{d.steps(d.SourceID)}
		}
		source["notice"] = d.view(d.SourceID)
		source["wake"] = d.Status == "blocked" || d.ended() && d.Status != "cancelled"
	}
	if err := appendChanges(tx, d.SourceID, []change{{"delegation.updated", source}}); err != nil {
		return err
	}
	if d.TargetMessage == "" {
		return nil
	}
	peer := object{"messageId": d.TargetMessage, "notice": d.view(d.TargetID), "wake": d.Status == "sent" || d.Status == "cancelled"}
	// Keep live milestones in Todo. Only the request, local discussion link and
	// final result need to remain in chat.
	if d.Status == "sent" || d.Status == "accepted" || d.ended() {
		request := object{"type": "steps", "title": d.SourceName + " → " + d.TargetName, "items": []object{{"title": d.label("收到委派：", "Received: ") + d.Task, "description": d.Brief, "status": "done"}}}
		if d.ended() {
			request = d.steps(d.TargetID)
		}
		blocks := []object{request}
		if d.ThreadID != "" {
			blocks = append(blocks, object{"type": "thread", "threadId": d.ThreadID})
		}
		peer["blocks"] = blocks
	}
	return appendChanges(tx, d.TargetID, []change{{"delegation.notified", peer}})
}

func delegationEvent(w *projectionWriter, e eventstore.Event, d object) {
	switch e.Type {
	case "attention.withdrawn":
		// The withdrawn attention itself remains closed on replay. Only discard
		// the unsent preview so a new one can use the same task key. A user's
		// explicit rejection is an answer, not a withdrawal, and stays final.
		w.run(`DELETE FROM project_delegations WHERE id=? AND project_id=? AND json_extract(snapshot,'$.status')='approval'`, d["attentionId"], e.ProjectID)
		return
	case "delegation.updated":
		var snapshot delegationRecord
		if err := json.Unmarshal([]byte(d.str("snapshot")), &snapshot); err != nil {
			w.err = err
			return
		}
		key := snapshot.Repository.taskKey(snapshot.Task)
		w.run(`INSERT INTO project_delegations(id,project_id,target_id,task_key,thread_id,snapshot,changed_seq)
   VALUES (?,?,?,?,nullif(?,''),?,?) ON CONFLICT(id) DO UPDATE SET
   thread_id=excluded.thread_id,snapshot=excluded.snapshot,changed_seq=excluded.changed_seq`, d["id"], e.ProjectID, d["targetId"], key, d["threadId"], d["snapshot"], e.Seq)
	case "delegation.notified":
	default:
		return
	}
	if d.str("messageId") == "" {
		return
	}
	if d["blocks"] != nil {
		w.run("UPDATE messages SET blocks=?, changed_seq=? WHERE id=? AND project_id=?", encoded(d["blocks"]), e.Seq, d["messageId"], e.ProjectID)
	}
	addEntry(w, e, coordinator(w, e.ProjectID), "note", nil, object{"type": "project-delegation", "data": d["notice"]}, d.yes("wake"))
}

func (d delegationRecord) label(zh, en string) string {
	if d.English {
		return en
	}
	return zh
}

func (d delegationRecord) steps(project string) object {
	label := d.label
	title := d.TargetName + " · " + d.Task
	if project == d.TargetID {
		title = label("来自 ", "From ") + d.SourceName + " · " + d.Task
	}
	items := []object{}
	step := func(title, status, detail string) {
		item := object{"title": title, "status": status}
		if detail != "" {
			item["description"] = detail
		}
		items = append(items, item)
	}
	step(label("已发送委派", "Request sent"), "done", "")
	if d.ThreadID != "" {
		step(label("已接手", "Accepted"), "done", "")
	}
	switch d.PRState {
	case "open":
		step(label("已开 PR", "PR opened"), "done", d.PR)
	case "merged":
		step(label("PR 已合并", "PR merged"), "done", d.PR)
	case "closed":
		step(label("PR 未合并已关闭", "PR closed without merging"), "failed", d.PR)
	}
	switch d.Status {
	case "sent":
		step(label("等待接手", "Awaiting acceptance"), "waiting", "")
	case "cancelled":
		step(label("已取消跟踪", "Tracking cancelled"), "done", "")
	case "declined":
		step(label("已拒绝", "Declined"), "failed", d.Summary)
	case "failed":
		if d.PRState != "closed" {
			step(label("处理失败", "Failed"), "failed", d.Summary)
		}
	case "blocked":
		step(label("需要处理", "Blocked"), "failed", d.Summary)
	case "delivered":
		step(label("已交付", "Delivered"), "done", d.Summary)
	case "published":
		step(label("已发布 · ", "Published · ")+d.Version, "done", d.Summary)
	default:
		switch {
		case d.PRState == "merged" && d.WaitForRelease:
			step(label("等待发布", "Awaiting release"), "waiting", d.Summary)
		case d.PRState == "merged":
			step(label("等待交付", "Awaiting delivery"), "waiting", d.Summary)
		case d.PRState == "open":
			step(label("等待合并", "Awaiting merge"), "waiting", d.Summary)
		default:
			step(label("处理中", "In progress"), "current", d.Summary)
		}
		if d.WaitForRelease && d.PRState != "merged" {
			step(label("发布新版", "Publish release"), "pending", "")
		}
	}
	return object{"type": "steps", "title": title, "items": items}
}
