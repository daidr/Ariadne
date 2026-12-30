package server

import (
	"context"

	"connectrpc.com/connect"
	"github.com/daidr/Ariadne/internal/core"
	ariadnev1 "github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1"
)

func (h *conversationServiceHandler) ListKnowledge(ctx context.Context, req *connect.Request[ariadnev1.ListKnowledgeRequest]) (*connect.Response[ariadnev1.ListKnowledgeResponse], error) {
	repo := h.api.options.Repository
	enabled, err := repo.KnowledgeProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := &ariadnev1.ListKnowledgeResponse{EnabledProjects: enabled}
	in := req.Msg
	if in.SettingsOnly {
		return connect.NewResponse(out), nil
	}
	var entries []core.KnowledgeItem
	if in.ProjectId != "personal" {
		if in.Preview {
			entries, err = repo.PreviewKnowledge(ctx, in.ProjectId)
		} else {
			entries, err = repo.ListKnowledge(ctx, in.ProjectId, in.Query, in.Before)
		}
	}
	if err != nil {
		return nil, err
	}
	if s := h.api.options.Settings; s != nil && (in.ProjectId == "" || in.ProjectId == "personal") && in.Before == 0 {
		personal := s.PersonalKnowledge()
		if in.Preview {
			personal = s.PreviewInstructions()
		}
		for _, row := range personal {
			k, ok := core.InstructionKnowledge(row.Body, in.Query)
			if !ok {
				continue
			}
			k.ID = row.ID
			k.Revision = row.Revision
			k.UpdatedAt = row.UpdatedAt
			k.Recipients = row.Recipients
			entries = append(entries, k)
		}
	}
	for _, k := range entries {
		entry := &ariadnev1.KnowledgeEntry{Id: k.ID, ProjectId: k.ProjectID, Title: k.Title, Body: k.Body, Topic: k.Topic, Source: k.Source, SourceId: k.SourceID, SourceVersion: k.SourceVersion, Url: k.URL, Revision: k.Revision, UpdatedAt: k.UpdatedAt, Recipients: k.Recipients}
		for _, e := range k.Evidence {
			entry.Evidence = append(entry.Evidence, &ariadnev1.KnowledgeEvidence{Source: e.Source, SourceId: e.SourceID, Title: e.Title, Version: e.Version, Conversation: e.Conversation, Url: e.URL, Quote: e.Quote})
		}
		out.Items = append(out.Items, entry)
	}
	return connect.NewResponse(out), nil
}

func (h *conversationServiceHandler) ChangeKnowledge(ctx context.Context, req *connect.Request[ariadnev1.ChangeKnowledgeRequest]) (*connect.Response[ariadnev1.ChangeKnowledgeResponse], error) {
	in := req.Msg
	var err error
	if in.ProjectId == "" && h.api.options.Settings != nil {
		if in.Action == "share" && in.Enabled {
			if _, err := h.api.options.Repository.GetProject(ctx, in.Recipient); err != nil {
				return nil, err
			}
		}
		err = h.api.options.Settings.ChangePersonalKnowledge(in.Action, in.Id, in.Body, in.Recipient, in.Revision, in.Enabled)
	} else {
		err = h.api.options.Repository.ChangeKnowledge(ctx, in.ProjectId, core.KnowledgeChange{Action: in.Action, ID: in.Id, Title: in.Title, Body: in.Body, Revision: in.Revision, Recipient: in.Recipient, Enabled: in.Enabled})
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&ariadnev1.ChangeKnowledgeResponse{}), nil
}
