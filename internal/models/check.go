package models

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/requestvars"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/sdk"
)

const defaultModelCheckTimeout = 20 * time.Second

func (registry *Registry) CheckModel(ctx context.Context, model *settings.ResolvedModel, locale string) (problem *domainerr.Error, err error) {
	defer func() {
		if value := recover(); value != nil {
			problem = domainerr.New("error.modelCheck", map[string]any{"detail": fmt.Sprint(value)})
			err = nil
		}
	}()
	if model == nil {
		return nil, nil
	}
	provider, exists := registry.Get(model.Provider.Kind)
	if !exists {
		return nil, domainerr.New("error.modelUnknown", map[string]any{"provider": model.Provider.Kind})
	}
	ctx, cancel := context.WithTimeout(ctx, defaultModelCheckTimeout)
	defer cancel()
	if provider.Check != nil {
		problem, err := provider.Check(ctx, model.Settings)
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.Canceled) {
				return domainerr.New("error.modelCheckTimeout", map[string]any{"seconds": int(defaultModelCheckTimeout / time.Second)}), nil
			}
			return nil, err
		}
		if problem == nil {
			return nil, nil
		}
		detail, exists := problem[locale]
		if !exists {
			detail = problem["zh-CN"]
		}
		return domainerr.New("error.modelCheck", map[string]any{"detail": detail}), nil
	}
	cache := false
	vars := requestvars.Context{Model: model.Model}
	request := sdk.Request{
		Model:    model.Model,
		Messages: []sdk.Message{{Role: "user", Content: "Hi"}},
		Tools:    []sdk.Tool{},
		Cache:    &cache,
		Headers:  requestvars.ExpandHeadersMap(model.Request["headers"], vars),
	}
	if extra, ok := model.Request["extraBody"].(map[string]any); ok {
		request.ExtraBody = requestvars.ExpandExtraBody(extra, vars)
	}
	for part := range provider.Stream(ctx, model.Settings, request) {
		if part.Type == "finish" && part.Reason == "error" {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return domainerr.New("error.modelCheckTimeout", map[string]any{"seconds": int(defaultModelCheckTimeout / time.Second)}), nil
			}
			return domainerr.New("error.modelCheck", map[string]any{"detail": part.Error}), nil
		}
		if part.Type == "alive" {
			continue
		}
		return nil, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.Canceled) {
		return domainerr.New("error.modelCheckTimeout", map[string]any{"seconds": int(defaultModelCheckTimeout / time.Second)}), nil
	}
	return nil, nil
}
