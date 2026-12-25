package server

import (
	"context"
	"slices"

	"connectrpc.com/connect"

	"github.com/daidr/Ariadne/internal/domainerr"
	ariadnev1 "github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/internal/statusbar"
	"github.com/daidr/Ariadne/sdk"
)

func (h *settingsServiceHandler) statusBarRegistry() *statusbar.Registry {
	if h.api.options.StatusBars != nil {
		return h.api.options.StatusBars
	}
	if h.api.options.StatusBar != nil {
		return h.api.options.StatusBar.Registry()
	}
	if h.api.options.Plugins != nil {
		return h.api.options.Plugins.StatusBars()
	}
	return nil
}

func (h *settingsServiceHandler) statusBarKinds() []sdk.StatusBarProviderInfo {
	if registry := h.statusBarRegistry(); registry != nil {
		return registry.Kinds()
	}
	return []sdk.StatusBarProviderInfo{}
}

func (h *settingsServiceHandler) statusBarSettingsView() (*ariadnev1.StatusBarSettings, error) {
	if h.api.options.Settings == nil {
		return nil, domainerr.NotFound("settings")
	}
	var ready func(string, settings.Object) bool
	if registry := h.statusBarRegistry(); registry != nil {
		ready = registry.Ready
	}
	var lastError func(string) string
	if h.api.options.StatusBar != nil {
		lastError = h.api.options.StatusBar.LastError
	}
	view := h.api.options.Settings.PublicStatusBar(h.statusBarKinds(), ready, lastError)
	return toProtoStatusBarSettings(view), nil
}

func (h *settingsServiceHandler) GetStatusBarSettings(
	_ context.Context,
	_ *connect.Request[ariadnev1.GetStatusBarSettingsRequest],
) (*connect.Response[ariadnev1.GetStatusBarSettingsResponse], error) {
	view, err := h.statusBarSettingsView()
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&ariadnev1.GetStatusBarSettingsResponse{
		StatusBar: view,
	}), nil
}

func (h *settingsServiceHandler) SaveStatusBarSettings(
	_ context.Context,
	req *connect.Request[ariadnev1.SaveStatusBarSettingsRequest],
) (*connect.Response[ariadnev1.SaveStatusBarSettingsResponse], error) {
	if h.api.options.Settings == nil {
		return nil, domainerr.NotFound("settings")
	}
	entries := make([]any, 0, len(req.Msg.GetEntries()))
	for _, entry := range req.Msg.GetEntries() {
		entries = append(entries, settings.Object{
			"id":      entry.GetId(),
			"enabled": entry.GetEnabled(),
			"scope":   entry.GetScope(),
			"align":   entry.GetAlign(),
		})
	}
	providers := map[string]any{}
	for kind, item := range req.Msg.GetProviders() {
		providers[kind] = settings.Object{
			"values": structToMap(item.GetValues()),
		}
	}
	input := settings.Object{
		"enabled":   req.Msg.GetEnabled(),
		"entries":   entries,
		"providers": providers,
	}
	var validate func(string, settings.Object) error
	if registry := h.statusBarRegistry(); registry != nil {
		validate = registry.Validate
	}
	if err := h.api.options.Settings.UpdateStatusBar(input, h.statusBarKinds(), validate); err != nil {
		return nil, err
	}
	if h.api.options.StatusBar != nil {
		h.api.options.StatusBar.InvalidateAll()
	}
	view, err := h.statusBarSettingsView()
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&ariadnev1.SaveStatusBarSettingsResponse{
		StatusBar: view,
	}), nil
}

func (h *settingsServiceHandler) CheckStatusBarProvider(
	ctx context.Context,
	req *connect.Request[ariadnev1.CheckStatusBarProviderRequest],
) (*connect.Response[ariadnev1.CheckStatusBarProviderResponse], error) {
	kind := req.Msg.GetKind()
	if kind == "" {
		return nil, badInput("kind")
	}
	var draft settings.Object
	if req.Msg.Draft != nil {
		draft = structToMap(req.Msg.Draft.GetValues())
	}
	var result sdk.StatusBarCheckResult
	var err error
	if h.api.options.StatusBar != nil {
		result, err = h.api.options.StatusBar.CheckProvider(ctx, kind, draft)
	} else {
		registry := h.statusBarRegistry()
		if registry == nil {
			return nil, domainerr.NotFound(kind)
		}
		provider, ok := registry.Get(kind)
		if !ok {
			return nil, domainerr.NotFound(kind)
		}
		var values settings.Object
		if h.api.options.Settings != nil {
			values, err = h.api.options.Settings.StatusBarDraftValues(kind, provider.Info(), draft, registry.Validate)
			if err != nil {
				return nil, err
			}
		} else {
			values = draft
		}
		result, err = registry.Check(ctx, kind, values)
	}
	if err != nil {
		return nil, err
	}
	resp := &ariadnev1.CheckStatusBarProviderResponse{
		Ok:      result.OK,
		Message: toProtoOptionalLocalizedText(result.Message),
	}
	if result.Status != nil {
		status := int32(*result.Status)
		resp.Status = &status
	}
	return connect.NewResponse(resp), nil
}

func (h *settingsServiceHandler) RefreshStatusBar(
	ctx context.Context,
	req *connect.Request[ariadnev1.RefreshStatusBarRequest],
) (*connect.Response[ariadnev1.RefreshStatusBarResponse], error) {
	if h.api.options.StatusBar == nil {
		return connect.NewResponse(&ariadnev1.RefreshStatusBarResponse{Ok: false}), nil
	}
	update, err := h.api.options.StatusBar.Refresh(ctx, req.Msg.GetConversationId(), req.Msg.GetProviderKind(), req.Msg.GetForce())
	if err != nil {
		return nil, err
	}
	if update != nil && update.Superseded {
		update = nil // invalidation already scheduled a fresh realtime snapshot
	}
	return connect.NewResponse(&ariadnev1.RefreshStatusBarResponse{
		Ok:     true,
		Update: toProtoStatusBarUpdate(update),
	}), nil
}

func toProtoStatusBarSettings(view settings.PublicStatusBarView) *ariadnev1.StatusBarSettings {
	entries := make([]*ariadnev1.StatusBarEntryConfig, 0, len(view.Entries))
	for _, entry := range view.Entries {
		entries = append(entries, &ariadnev1.StatusBarEntryConfig{
			Id:      entry.ID,
			Enabled: entry.Enabled,
			Scope:   entry.Scope,
			Align:   entry.Align,
		})
	}
	providers := make([]*ariadnev1.StatusBarProviderView, 0, len(view.Providers))
	for _, item := range view.Providers {
		providers = append(providers, &ariadnev1.StatusBarProviderView{
			Kind:           item.Info.Kind,
			Title:          toProtoLocalizedText(item.Info.Title),
			Description:    toProtoOptionalLocalizedText(item.Info.Description),
			Settings:       toProtoSettingsSchema(item.Info.Settings),
			Scope:          item.Info.Scope,
			CacheScope:     item.Info.CacheScope,
			MinIntervalSec: int32(item.Info.MinIntervalSec),
			UsesNetwork:    item.Info.UsesNetwork,
			SupportsCheck:  item.Info.Capabilities.SupportsCheck,
			PluginId:       protoOptNonEmptyStr(item.Info.PluginID),
			Values:         mapToStruct(item.Values),
			SecretsSet:     slices.Clone(item.SecretsSet),
			Ready:          item.Ready,
			LastError:      protoOptNonEmptyStr(item.LastError),
		})
	}
	return &ariadnev1.StatusBarSettings{
		Enabled:   view.Enabled,
		Entries:   entries,
		Providers: providers,
	}
}

func toProtoStatusBarUpdate(update *statusbar.Update) *ariadnev1.StatusBarUpdate {
	if update == nil {
		return nil
	}
	items := make([]*ariadnev1.StatusBarItemView, 0, len(update.Items))
	for _, item := range update.Items {
		protoItem := &ariadnev1.StatusBarItemView{
			Id:         item.ID,
			ProviderId: item.ProviderID,
			Text:       item.Text,
			Tone:       item.Tone,
			Dot:        item.Dot,
			Icon:       protoOptNonEmptyStr(item.Icon),
			Align:      item.Align,
			Tooltip:    protoOptNonEmptyStr(item.Tooltip),
			Streaming:  item.Streaming,
		}
		if item.Detail != nil {
			rows := make([]*ariadnev1.StatusBarDetailRow, 0, len(item.Detail.Rows))
			for _, row := range item.Detail.Rows {
				rows = append(rows, &ariadnev1.StatusBarDetailRow{
					Label: row.Label,
					Value: row.Value,
					Tone:  protoOptNonEmptyStr(row.Tone),
				})
			}
			protoItem.Detail = &ariadnev1.StatusBarDetail{
				Title: item.Detail.Title,
				Rows:  rows,
			}
		}
		if item.Action != nil {
			protoItem.Action = &ariadnev1.StatusBarAction{
				Kind:  item.Action.Kind,
				Value: protoOptNonEmptyStr(item.Action.Value),
				Label: protoOptNonEmptyStr(item.Action.Label),
			}
		}
		items = append(items, protoItem)
	}
	return &ariadnev1.StatusBarUpdate{
		ProjectId:      update.ProjectID,
		ConversationId: update.ConversationID,
		Items:          items,
		UpdatedAt:      update.UpdatedAt,
	}
}
