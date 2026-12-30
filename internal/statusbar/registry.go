// Package statusbar renders built-in and plugin-provided conversation status bar items,
// manages throttling and TTL caches, and publishes transient snapshots over realtime.State.
package statusbar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/sdk"
)

const (
	ScopeAll         = "all"
	ScopeThread      = "thread"
	ScopeCoordinator = "coordinator"

	CacheScopeGlobal       = "global"
	CacheScopeProject      = "project"
	CacheScopeConversation = "conversation"

	MinNetworkIntervalSec = 15
	DefaultNetworkTTLSec  = 60
)

// Registry owns registration, validation, and inspection of status bar providers.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]*sdk.StatusBarProvider
	order     []string
	listeners []func()
}

func NewRegistry() *Registry {
	return &Registry{providers: map[string]*sdk.StatusBarProvider{}}
}

func (registry *Registry) OnChange(fn func()) {
	if fn == nil {
		return
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.listeners = append(registry.listeners, fn)
}

func (registry *Registry) notifyChanged() {
	registry.mu.RLock()
	listeners := slices.Clone(registry.listeners)
	registry.mu.RUnlock()
	for _, fn := range listeners {
		func() {
			defer func() { recover() }()
			fn()
		}()
	}
}

func copyLocalizedText(value sdk.LocalizedText) sdk.LocalizedText {
	if value == nil {
		return nil
	}
	out := make(sdk.LocalizedText, len(value))
	for key, text := range value {
		out[key] = text
	}
	return out
}

func copySettingsSchema(schema sdk.SettingsSchema) sdk.SettingsSchema {
	out := sdk.SettingsSchema{
		Type:       schema.Type,
		Required:   append([]string(nil), schema.Required...),
		FieldOrder: append([]string(nil), schema.FieldOrder...),
		Properties: map[string]sdk.SettingField{},
	}
	if out.Type == "" {
		out.Type = "object"
	}
	for key, field := range schema.Properties {
		field.Title = copyLocalizedText(field.Title)
		field.Description = copyLocalizedText(field.Description)
		field.Options = append([]string(nil), field.Options...)
		out.Properties[key] = field
	}
	return out
}

func normalizeScope(scope string) string {
	switch scope {
	case ScopeThread, ScopeCoordinator, ScopeAll:
		return scope
	default:
		return ScopeAll
	}
}

func normalizeCacheScope(scope string) string {
	switch scope {
	case CacheScopeGlobal, CacheScopeProject, CacheScopeConversation:
		return scope
	default:
		return CacheScopeConversation
	}
}

func copyProvider(provider sdk.StatusBarProvider) sdk.StatusBarProvider {
	owned := provider
	owned.Title = copyLocalizedText(provider.Title)
	owned.Description = copyLocalizedText(provider.Description)
	owned.Settings = copySettingsSchema(provider.Settings)
	owned.Scope = normalizeScope(provider.Scope)
	owned.CacheScope = normalizeCacheScope(provider.CacheScope)
	owned.Events = slices.Clone(provider.Events)
	if owned.UsesNetwork {
		if owned.MinIntervalSec <= 0 {
			owned.MinIntervalSec = DefaultNetworkTTLSec
		}
		if owned.MinIntervalSec < MinNetworkIntervalSec {
			owned.MinIntervalSec = MinNetworkIntervalSec
		}
	} else if owned.MinIntervalSec < 0 {
		owned.MinIntervalSec = 0
	}
	if owned.Check != nil {
		owned.Capabilities.SupportsCheck = true
	}
	return owned
}

func cloneSettingsMap(values map[string]any) map[string]any {
	if len(values) == 0 {
		return map[string]any{}
	}
	data, err := json.Marshal(values)
	if err != nil {
		out := make(map[string]any, len(values))
		for key, value := range values {
			out[key] = value
		}
		return out
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

func validateSchema(schema sdk.SettingsSchema) error {
	if schema.Type != "" && schema.Type != "object" {
		return errors.New("status bar provider settings schema must have type object")
	}
	for _, key := range schema.Required {
		if _, ok := schema.Properties[key]; !ok {
			return fmt.Errorf("status bar provider required setting %q has no field", key)
		}
	}
	for key, field := range schema.Properties {
		if field.Secret && (field.Type != "string" || field.Default != nil || len(field.Options) > 0) {
			return fmt.Errorf("status bar provider secret setting %q must be a plain string without default", key)
		}
	}
	return nil
}

func settingPresent(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return typed != ""
	case float64:
		return !math.IsNaN(typed) && !math.IsInf(typed, 0)
	case bool:
		return true
	default:
		return true
	}
}

func (registry *Registry) Register(provider sdk.StatusBarProvider) (func(), error) {
	if provider.Kind == "" || provider.Render == nil {
		return nil, errors.New("status bar provider requires kind and render")
	}
	if err := validateSchema(provider.Settings); err != nil {
		return nil, err
	}
	owned := copyProvider(provider)
	registry.mu.Lock()
	if _, exists := registry.providers[owned.Kind]; exists {
		registry.mu.Unlock()
		return nil, fmt.Errorf("status bar provider %q already registered", owned.Kind)
	}
	entry := &owned
	registry.providers[owned.Kind] = entry
	registry.order = append(registry.order, owned.Kind)
	registry.mu.Unlock()
	registry.notifyChanged()
	return func() {
		registry.mu.Lock()
		if registry.providers[owned.Kind] != entry {
			registry.mu.Unlock()
			return
		}
		delete(registry.providers, owned.Kind)
		registry.order = slices.DeleteFunc(registry.order, func(kind string) bool { return kind == owned.Kind })
		registry.mu.Unlock()
		registry.notifyChanged()
	}, nil
}

// RefreshTitle keeps a live provider's identity, order and settings while
// invalidating cached renders after its implementation has changed.
func (registry *Registry) RefreshTitle(kind string, title sdk.LocalizedText) {
	registry.mu.Lock()
	if entry := registry.providers[kind]; entry != nil {
		entry.Title = copyLocalizedText(title)
	}
	registry.mu.Unlock()
	registry.notifyChanged()
}

func (registry *Registry) Get(kind string) (sdk.StatusBarProvider, bool) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	entry, ok := registry.providers[kind]
	if !ok {
		return sdk.StatusBarProvider{}, false
	}
	return copyProvider(*entry), true
}

func (registry *Registry) Kinds() []sdk.StatusBarProviderInfo {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	out := make([]sdk.StatusBarProviderInfo, 0, len(registry.order))
	for _, kind := range registry.order {
		if entry := registry.providers[kind]; entry != nil {
			out = append(out, copyProvider(*entry).Info())
		}
	}
	return out
}

func (registry *Registry) Providers() []sdk.StatusBarProvider {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	out := make([]sdk.StatusBarProvider, 0, len(registry.order))
	for _, kind := range registry.order {
		if entry := registry.providers[kind]; entry != nil {
			out = append(out, copyProvider(*entry))
		}
	}
	return out
}

func (registry *Registry) Validate(kind string, values map[string]any) error {
	provider, ok := registry.Get(kind)
	if !ok {
		return domainerr.NotFound(kind)
	}
	if provider.ValidateSettings != nil {
		return provider.ValidateSettings(cloneSettingsMap(values))
	}
	return nil
}

func (registry *Registry) Ready(kind string, values map[string]any) bool {
	provider, ok := registry.Get(kind)
	if !ok {
		return false
	}
	cloned := cloneSettingsMap(values)
	if provider.Ready != nil {
		return provider.Ready(cloned)
	}
	for _, required := range provider.Settings.Required {
		if !settingPresent(cloned[required]) {
			return false
		}
	}
	return true
}

func (registry *Registry) Check(ctx context.Context, kind string, values map[string]any) (sdk.StatusBarCheckResult, error) {
	provider, ok := registry.Get(kind)
	if !ok {
		return sdk.StatusBarCheckResult{}, domainerr.NotFound(kind)
	}
	if provider.Check == nil {
		return sdk.StatusBarCheckResult{}, domainerr.New("error.invalidBody", map[string]any{"reason": "check"})
	}
	cloned := cloneSettingsMap(values)
	if provider.ValidateSettings != nil {
		if err := provider.ValidateSettings(cloned); err != nil {
			return sdk.StatusBarCheckResult{}, err
		}
	}
	return provider.Check(ctx, cloned)
}
