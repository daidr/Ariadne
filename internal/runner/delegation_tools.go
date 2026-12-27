package runner

import (
	"context"
	"errors"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/transcript"
)

func (turn *turn) delegationTools() []tool {
	project := turn.conversation.ProjectID
	return []tool{
		specification("delegate_project", "Only for an explicit user assignment in this coordinator chat, never for issue lookup. Preview a single task to another existing project by exact unique name. Use a stable task (e.g. owner/repo#589) and a minimal brief with acceptance criteria; no secrets, chat history or grants. Set waitForRelease when integration needs a published version. Only the user's confirmation sends it. Do not ask again or retry after denial.", args{"target": field("string"), "task": field("string"), "brief": field("string"), "waitForRelease": field("boolean")}, []string{"target", "task", "brief"}, func(ctx context.Context, input args) (string, error) {
			if !turn.directUserMessage {
				return "", errors.New("a fresh user message in the coordinator chat is required; delegations cannot be forwarded")
			}
			wait, _ := input["waitForRelease"].(bool)
			d, err := turn.Repository.RequestDelegation(ctx, project, core.DelegationRequest{Target: text(input, "target"), Task: text(input, "task"), Brief: text(input, "brief"), WaitForRelease: wait, English: turn.Settings != nil && turn.Settings.Locale() == "en"})
			if err != nil {
				return "", err
			}
			return transcript.DelegationData(d), nil
		}),
		readOnlySpec("list_delegations", "Read the latest 50 incoming and outgoing delegations in this project, or one by id. Includes the current revision and any local threadId.", args{"id": field("string")}, nil, func(ctx context.Context, input args) (string, error) {
			list, err := turn.Repository.Delegations(ctx, project, text(input, "id"))
			if err != nil {
				return "", err
			}
			return transcript.DelegationData(list), nil
		}),
		specification("update_delegation", "Use the latest id and revision. Receiver: accepted starts the local thread; declined needs a reason. Send progress, blocked, failed, delivered or published with a concise shareable summary. Published also requires version and evidence in summary. Sender: cancel tracking only on direct user request. No summary for accepted or cancel. Never include private logs, approvals or user messages.", args{"id": field("string"), "revision": field("integer"), "action": args{"type": "string", "enum": []string{"accepted", "declined", "progress", "blocked", "failed", "delivered", "published", "cancel"}}, "summary": field("string"), "version": field("string")}, []string{"id", "revision", "action"}, func(ctx context.Context, input args) (string, error) {
			revision, err := artifactInteger(input["revision"], "revision")
			if err != nil {
				return "", err
			}
			action := text(input, "action")
			if action == "cancel" && !turn.directUserMessage {
				return "", errors.New("cancellation requires a direct user request")
			}
			d, err := turn.Repository.UpdateDelegation(ctx, project, core.DelegationUpdate{ID: text(input, "id"), Revision: int(revision), Action: action, Summary: text(input, "summary"), Version: text(input, "version")})
			if err != nil {
				return "", err
			}
			return transcript.DelegationData(d), nil
		}),
	}
}
