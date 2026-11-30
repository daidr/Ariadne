package settings

import (
	"slices"
	"strconv"
	"strings"

	"github.com/daidr/Ariadne/internal/textutil"
	"github.com/daidr/Ariadne/sdk"
)

const (
	StatusBarPluginPrefix = "plugin:"
	maxStatusBarEntries   = 64
)

type StatusBarEntryConfig struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	Scope   string `json:"scope"`
	Align   string `json:"align"`
}

type StatusBarConfig struct {
	Enabled   bool                   `json:"enabled"`
	Entries   []StatusBarEntryConfig `json:"entries"`
	Providers map[string]Object      `json:"providers"`
}

type PublicStatusBarProviderView struct {
	Info       sdk.StatusBarProviderInfo
	Values     Object
	SecretsSet []string
	Ready      bool
	LastError  string
}

type PublicStatusBarView struct {
	Enabled   bool
	Entries   []StatusBarEntryConfig
	Providers []PublicStatusBarProviderView
}

var defaultBuiltinStatusBarEntries = []StatusBarEntryConfig{
	{ID: "builtin.ttft", Enabled: true, Scope: "all", Align: "left"},
	{ID: "builtin.tps", Enabled: true, Scope: "all", Align: "left"},
	{ID: "builtin.context", Enabled: true, Scope: "all", Align: "left"},
	{ID: "builtin.cost", Enabled: true, Scope: "all", Align: "left"},
	{ID: "builtin.branch", Enabled: true, Scope: "thread", Align: "left"},
	{ID: "builtin.cache_rate", Enabled: false, Scope: "all", Align: "left"},
	{ID: "builtin.tokens", Enabled: false, Scope: "all", Align: "left"},
	{ID: "builtin.model", Enabled: false, Scope: "all", Align: "right"},
	{ID: "builtin.active_threads", Enabled: false, Scope: "coordinator", Align: "right"},
}

func DefaultStatusBarEntries() []StatusBarEntryConfig {
	return slices.Clone(defaultBuiltinStatusBarEntries)
}

func IsBuiltinStatusBarID(id string) bool {
	for _, entry := range defaultBuiltinStatusBarEntries {
		if entry.ID == id {
			return true
		}
	}
	return false
}

func StatusBarPluginEntryID(kind string) string {
	return StatusBarPluginPrefix + kind
}

func StatusBarPluginKind(entryID string) (string, bool) {
	if !strings.HasPrefix(entryID, StatusBarPluginPrefix) {
		return "", false
	}
	kind := strings.TrimPrefix(entryID, StatusBarPluginPrefix)
	if kind == "" {
		return "", false
	}
	return kind, true
}

func normalizeStatusBarScope(scope, fallback string) string {
	switch scope {
	case "all", "thread", "coordinator":
		return scope
	}
	switch fallback {
	case "all", "thread", "coordinator":
		return fallback
	default:
		return "all"
	}
}

func normalizeStatusBarAlign(align, fallback string) string {
	switch align {
	case "left", "right":
		return align
	}
	if fallback == "right" {
		return "right"
	}
	return "left"
}

func statusBarProviderInfo(kinds []sdk.StatusBarProviderInfo, kind string) (sdk.StatusBarProviderInfo, bool) {
	for _, info := range kinds {
		if info.Kind == kind {
			return info, true
		}
	}
	return sdk.StatusBarProviderInfo{}, false
}

func decodeStatusBarRaw(config Object) StatusBarConfig {
	section := object(config["statusBar"])
	out := StatusBarConfig{
		Enabled:   notificationBool(section, "enabled", true),
		Entries:   []StatusBarEntryConfig{},
		Providers: map[string]Object{},
	}
	seen := map[string]bool{}
	for _, raw := range list(section["entries"]) {
		entry := object(raw)
		id := textutil.Trim(text(entry["id"]))
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out.Entries = append(out.Entries, StatusBarEntryConfig{
			ID:      id,
			Enabled: notificationBool(entry, "enabled", true),
			Scope:   normalizeStatusBarScope(text(entry["scope"]), "all"),
			Align:   normalizeStatusBarAlign(text(entry["align"]), "left"),
		})
	}
	for kind, raw := range object(section["providers"]) {
		if entry, ok := raw.(map[string]any); ok {
			out.Providers[kind] = cloneMap(entry)
		}
	}
	return out
}

// resolveStatusBarEntries merges saved entry order/settings with all built-ins and
// currently registered plugin providers. When includeUnloaded is true (used by
// PublicStatusBar for the settings UI), previously saved entries for unloaded plugins
// are retained in order so users can inspect or permanently remove them.
func resolveStatusBarEntries(saved []StatusBarEntryConfig, kinds []sdk.StatusBarProviderInfo, includeUnloaded bool) []StatusBarEntryConfig {
	knownKinds := make(map[string]sdk.StatusBarProviderInfo, len(kinds))
	for _, info := range kinds {
		knownKinds[info.Kind] = info
	}
	out := make([]StatusBarEntryConfig, 0, len(defaultBuiltinStatusBarEntries)+len(kinds))
	seen := map[string]bool{}
	for _, entry := range saved {
		if seen[entry.ID] {
			continue
		}
		if IsBuiltinStatusBarID(entry.ID) {
			seen[entry.ID] = true
			out = append(out, entry)
			continue
		}
		if kind, ok := StatusBarPluginKind(entry.ID); ok {
			if _, exists := knownKinds[kind]; exists || includeUnloaded {
				seen[entry.ID] = true
				out = append(out, entry)
			}
		}
	}
	for _, def := range defaultBuiltinStatusBarEntries {
		if !seen[def.ID] {
			seen[def.ID] = true
			out = append(out, def)
		}
	}
	for _, info := range kinds {
		id := StatusBarPluginEntryID(info.Kind)
		if !seen[id] {
			seen[id] = true
			out = append(out, StatusBarEntryConfig{
				ID:      id,
				Enabled: true,
				Scope:   normalizeStatusBarScope(info.Scope, "all"),
				Align:   "right",
			})
		}
	}
	return out
}

func (store *Store) StatusBar(kinds []sdk.StatusBarProviderInfo) StatusBarConfig {
	raw := decodeStatusBarRaw(store.snapshot())
	raw.Entries = resolveStatusBarEntries(raw.Entries, kinds, false)
	return raw
}

func (store *Store) StatusBarProviderValues(kind string, schema sdk.SettingsSchema) Object {
	raw := decodeStatusBarRaw(store.snapshot())
	return effectiveSearchValues(schema, raw.Providers[kind])
}

func (store *Store) ModelShowCost() bool {
	return object(store.snapshot()["models"])["showCost"] == true
}

func (store *Store) ActiveStatusBarKinds(kinds []sdk.StatusBarProviderInfo) []string {
	cfg := store.StatusBar(kinds)
	if !cfg.Enabled {
		return []string{}
	}
	out := []string{}
	for _, entry := range cfg.Entries {
		if !entry.Enabled {
			continue
		}
		if kind, ok := StatusBarPluginKind(entry.ID); ok {
			out = append(out, kind)
		}
	}
	return out
}

func (store *Store) PublicStatusBar(
	kinds []sdk.StatusBarProviderInfo,
	ready func(string, Object) bool,
	lastError func(string) string,
) PublicStatusBarView {
	cfg := decodeStatusBarRaw(store.snapshot())
	cfg.Entries = resolveStatusBarEntries(cfg.Entries, kinds, true)
	providers := make([]PublicStatusBarProviderView, 0, len(kinds))
	for _, info := range kinds {
		stored := cfg.Providers[info.Kind]
		effective := effectiveSearchValues(info.Settings, stored)
		isReady := searchRequiredReady(info.Settings, effective)
		if ready != nil {
			isReady = ready(info.Kind, effective)
		}
		publicValues := Object{}
		secretsSet := []string{}
		for _, key := range namesOfFields(info.Settings.Properties) {
			field := info.Settings.Properties[key]
			if field.Secret {
				if truthy(stored[key]) {
					secretsSet = append(secretsSet, key)
				}
				continue
			}
			if value, exists := stored[key]; exists && value != nil {
				publicValues[key] = value
			} else if field.Type == "boolean" && field.Default != nil {
				publicValues[key] = field.Default
			}
		}
		errMsg := ""
		if lastError != nil {
			errMsg = lastError(info.Kind)
		}
		providers = append(providers, PublicStatusBarProviderView{
			Info:       info,
			Values:     publicValues,
			SecretsSet: secretsSet,
			Ready:      isReady,
			LastError:  errMsg,
		})
	}
	return PublicStatusBarView{
		Enabled:   cfg.Enabled,
		Entries:   cfg.Entries,
		Providers: providers,
	}
}

func mergeStatusBarProviderValues(before Object, edits Object, info sdk.StatusBarProviderInfo, validate func(string, Object) error) (Object, error) {
	service := cloneMap(before)
	for _, key := range names(edits) {
		field, exists := info.Settings.Properties[key]
		if !exists {
			return nil, bad(key)
		}
		raw := edits[key]
		if field.Secret {
			if raw == nil {
				delete(service, key)
			} else {
				value, ok := raw.(string)
				if !ok {
					return nil, bad(key)
				}
				value = textutil.Trim(value)
				if value != "" {
					if !validSearchValue(field, value) {
						return nil, bad(key)
					}
					service[key] = value
				}
			}
			continue
		}
		if raw == nil {
			delete(service, key)
			continue
		}
		if field.Type == "string" {
			value, ok := raw.(string)
			if !ok {
				return nil, bad(key)
			}
			value = textutil.Trim(value)
			if !validSearchValue(field, value) {
				return nil, bad(key)
			}
			service[key] = value
			continue
		}
		if !validSearchValue(field, raw) {
			return nil, bad(key)
		}
		service[key] = raw
	}
	if validate != nil {
		if err := validate(info.Kind, effectiveSearchValues(info.Settings, service)); err != nil {
			return nil, err
		}
	}
	return service, nil
}

func (store *Store) StatusBarDraftValues(
	kind string,
	info sdk.StatusBarProviderInfo,
	draft Object,
	validate func(string, Object) error,
) (Object, error) {
	cfg := decodeStatusBarRaw(store.snapshot())
	values := cloneMap(cfg.Providers[kind])
	if len(draft) > 0 {
		merged, err := mergeStatusBarProviderValues(values, draft, info, validate)
		if err != nil {
			return nil, err
		}
		values = merged
	}
	return effectiveSearchValues(info.Settings, values), nil
}

func (store *Store) UpdateStatusBar(input Object, kinds []sdk.StatusBarProviderInfo, validate func(string, Object) error) error {
	return store.update(func(config Object) error {
		before := object(config["statusBar"])
		next := cloneMap(before)
		next["enabled"] = notificationBool(input, "enabled", notificationBool(before, "enabled", true))

		if rawEntries, exists := input["entries"]; exists {
			items, ok := rawEntries.([]any)
			if !ok || len(items) > maxStatusBarEntries {
				return bad("entries")
			}
			prevUnloaded := map[string]bool{}
			for _, raw := range list(before["entries"]) {
				prev := object(raw)
				id := textutil.Trim(text(prev["id"]))
				if kind, isPlugin := StatusBarPluginKind(id); isPlugin {
					if _, known := statusBarProviderInfo(kinds, kind); !known {
						prevUnloaded[id] = true
					}
				}
			}
			seen := map[string]bool{}
			encoded := make([]any, 0, len(items))
			for index, raw := range items {
				entry := object(raw)
				at := "entries[" + strconv.Itoa(index) + "]"
				id := textutil.Trim(text(entry["id"]))
				if id == "" || seen[id] {
					return bad(at + ".id")
				}
				if !IsBuiltinStatusBarID(id) {
					kind, isPlugin := StatusBarPluginKind(id)
					if !isPlugin {
						return bad(at + ".id")
					}
					if _, known := statusBarProviderInfo(kinds, kind); !known && !prevUnloaded[id] {
						return bad(at + ".id")
					}
				}
				scope := text(entry["scope"])
				if scope != "all" && scope != "thread" && scope != "coordinator" {
					return bad(at + ".scope")
				}
				align := text(entry["align"])
				if align != "left" && align != "right" {
					return bad(at + ".align")
				}
				seen[id] = true
				encoded = append(encoded, Object{
					"id":      id,
					"enabled": notificationBool(entry, "enabled", true),
					"scope":   scope,
					"align":   align,
				})
			}
			next["entries"] = encoded
		}

		if rawProviders, exists := input["providers"]; exists {
			edits, ok := rawProviders.(map[string]any)
			if !ok {
				return bad("providers")
			}
			storedProviders, err := clone(object(before["providers"]))
			if err != nil {
				return err
			}
			for _, kind := range names(edits) {
				info, ok := statusBarProviderInfo(kinds, kind)
				if !ok {
					return bad("providers." + kind)
				}
				entry, ok := edits[kind].(map[string]any)
				if !ok {
					return bad("providers." + kind)
				}
				prevValues := cloneMap(object(storedProviders[kind]))
				if rawValues, hasValues := entry["values"]; hasValues && rawValues != nil {
					valueMap, ok := rawValues.(map[string]any)
					if !ok {
						return bad("providers." + kind + ".values")
					}
					merged, err := mergeStatusBarProviderValues(prevValues, valueMap, info, validate)
					if err != nil {
						return err
					}
					prevValues = merged
				}
				storedProviders[kind] = prevValues
			}
			next["providers"] = storedProviders
		}

		config["statusBar"] = next
		return nil
	})
}
