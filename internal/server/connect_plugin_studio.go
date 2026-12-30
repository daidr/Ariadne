package server

import (
	"context"
	"math"
	"slices"

	"connectrpc.com/connect"

	"github.com/daidr/Ariadne/internal/domainerr"
	pb "github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1"
	"github.com/daidr/Ariadne/internal/pluginstudio"
	"github.com/daidr/Ariadne/internal/providers/anthropic"
	"github.com/daidr/Ariadne/internal/providers/openai"
	"github.com/daidr/Ariadne/internal/statusbar"
	"github.com/daidr/Ariadne/sdk"
)

func (h *pluginServiceHandler) draftView(d pluginstudio.Draft) *pb.PluginDraft {
	out := &pb.PluginDraft{Id: d.ID, Revision: d.Revision, Name: d.Name(), Source: d.Source, Active: d.Active.Source, CanRestore: d.CanRestore(), Failure: d.Failure, HasPrevious: d.Previous.Source != ""}
	for _, m := range d.Messages {
		out.Messages = append(out.Messages, &pb.PluginDraftMessage{Role: m.Role, Text: m.Text})
	}
	if d.Active.Source != "" {
		out.Visible = slices.Contains(h.api.options.Settings.ActiveStatusBarKinds(h.api.options.StatusBars.Kinds()), d.ID)
	}
	return out
}

// Only use the built-in stateless API adapters. A path plugin with the same
// provider kind must not intercept the source when a builtin is disabled.
func (h *pluginServiceHandler) draftModels() []sdk.ModelProviderInfo {
	var kinds = []sdk.ModelProviderInfo{}
	for _, r := range h.api.options.Plugins.Records() {
		if r.Source != "builtin" || r.Status != "loaded" || r.ID == nil {
			continue
		}
		switch *r.ID {
		case openai.PluginID:
			kinds = append(kinds, openai.ModelProvider(h.api.options.HTTPClient, h.api.options.Now).Info)
		case anthropic.PluginID:
			kinds = append(kinds, anthropic.ModelProvider(h.api.options.HTTPClient, h.api.options.Now).Info)
		}
	}
	return kinds
}

func (h *pluginServiceHandler) OpenPluginDraft(ctx context.Context, req *connect.Request[pb.OpenPluginDraftRequest]) (*connect.Response[pb.OpenPluginDraftResponse], error) {
	s := h.api.studio
	if s == nil {
		return nil, badInput("plugins")
	}
	var d pluginstudio.Draft
	var err error
	if req.Msg.Id == "" {
		d, err = s.Create(ctx)
	} else {
		d, err = s.Get(req.Msg.Id)
	}
	if err != nil {
		return nil, err
	}
	out := &pb.OpenPluginDraftResponse{Draft: h.draftView(d)}
	for _, choice := range h.api.options.Settings.ModelChoices(h.draftModels()) {
		m := choice.(map[string]any)
		id, _ := m["id"].(string)
		label, _ := m["label"].(string)
		out.Models = append(out.Models, &pb.PluginDraftModel{Id: id, Label: label, Preferred: m["threadDefault"] == true})
	}
	return connect.NewResponse(out), nil
}

func (h *pluginServiceHandler) UpdatePluginDraft(ctx context.Context, req *connect.Request[pb.UpdatePluginDraftRequest]) (*connect.Response[pb.UpdatePluginDraftResponse], error) {
	s := h.api.studio
	if s == nil {
		return nil, badInput("plugins")
	}
	d, err := s.Read(req.Msg.Id, req.Msg.Revision)
	if err != nil {
		return nil, err
	}
	out := &pb.UpdatePluginDraftResponse{}
	switch change := req.Msg.Change.(type) {
	case *pb.UpdatePluginDraftRequest_Source:
		d, err = s.Save(ctx, d, change.Source)
	case *pb.UpdatePluginDraftRequest_Delete:
		if !change.Delete {
			return nil, badInput("delete")
		}
		if err = s.Delete(ctx, d.ID, d.Revision); err != nil {
			return nil, err
		}
		return connect.NewResponse(out), nil
	default:
		if !req.Msg.GetApply() && !req.Msg.GetRestore() {
			return nil, badInput("change")
		}
		d, out.Diagnostic, err = s.Publish(ctx, d, req.Msg.GetRestore())
	}
	if err != nil {
		return nil, err
	}
	out.Draft = h.draftView(d)
	return connect.NewResponse(out), nil
}

func (h *pluginServiceHandler) PreviewPluginDraft(ctx context.Context, req *connect.Request[pb.PreviewPluginDraftRequest]) (*connect.Response[pb.PreviewPluginDraftResponse], error) {
	s := h.api.studio
	if s == nil {
		return nil, badInput("plugins")
	}
	m := req.Msg
	if math.IsNaN(m.Speed) || m.Speed < 0 || m.Speed > 10000 {
		return nil, badInput("speed")
	}
	d, err := s.Read(m.Id, m.Revision)
	if err != nil {
		return nil, err
	}
	r, err := s.Preview(ctx, d, m.Speed, m.Active)
	if err != nil {
		return nil, err
	}
	items := statusbar.SanitizePluginItems(d.ID, "right", r.Items)
	return connect.NewResponse(&pb.PreviewPluginDraftResponse{Name: r.Name, Diagnostic: r.Diagnostic, Update: toProtoStatusBarUpdate(&statusbar.Update{Items: items})}), nil
}

func (h *pluginServiceHandler) ChatPluginDraft(ctx context.Context, req *connect.Request[pb.ChatPluginDraftRequest]) (*connect.Response[pb.ChatPluginDraftResponse], error) {
	s := h.api.studio
	if s == nil {
		return nil, badInput("plugins")
	}
	m := req.Msg
	d, err := s.Read(m.Id, m.Revision)
	if err != nil {
		return nil, err
	}
	model, err := h.api.options.Settings.ResolveNamedModel(m.Model, h.draftModels())
	if err != nil || model == nil {
		return nil, domainerr.New("plugins.noModel", nil)
	}
	var provider sdk.ModelProvider
	switch model.Provider.Kind {
	case "openai-compatible":
		provider = openai.ModelProvider(h.api.options.HTTPClient, h.api.options.Now)
	case "anthropic":
		provider = anthropic.ModelProvider(h.api.options.HTTPClient, h.api.options.Now)
	default:
		return nil, badInput("model")
	}
	d, err = s.Chat(ctx, d, m.Prompt, model, provider)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.ChatPluginDraftResponse{Draft: h.draftView(d)}), nil
}
