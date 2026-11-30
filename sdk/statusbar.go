package sdk

import "context"

// StatusBarCapabilities describes optional features of a status bar provider.
type StatusBarCapabilities struct {
	SupportsCheck bool `json:"supportsCheck,omitempty"`
}

// StatusBarProviderInfo is the public metadata and settings schema of a status bar provider.
type StatusBarProviderInfo struct {
	Kind           string                `json:"kind"`
	Title          LocalizedText         `json:"title"`
	Description    LocalizedText         `json:"description,omitempty"`
	Settings       SettingsSchema        `json:"settings"`
	Scope          string                `json:"scope,omitempty"`
	CacheScope     string                `json:"cacheScope,omitempty"`
	MinIntervalSec int                   `json:"minIntervalSec,omitempty"`
	Events         []string              `json:"events,omitempty"`
	UsesNetwork    bool                  `json:"usesNetwork,omitempty"`
	PluginID       string                `json:"pluginId,omitempty"`
	Capabilities   StatusBarCapabilities `json:"capabilities,omitempty"`
}

// StatusBarProjectContext exposes read-only project fields to status bar providers.
type StatusBarProjectContext struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	ActiveThreads int    `json:"activeThreads"`
}

// StatusBarUsageContext exposes cumulative conversation token usage and costs.
type StatusBarUsageContext struct {
	Input      int64              `json:"input"`
	Output     int64              `json:"output"`
	Cached     int64              `json:"cached"`
	CacheWrite int64              `json:"cacheWrite"`
	Reasoning  int64              `json:"reasoning"`
	Cost       map[string]float64 `json:"cost,omitempty"`
}

// StatusBarConversationContext exposes read-only conversation state to status bar providers.
type StatusBarConversationContext struct {
	ID            string                 `json:"id"`
	Role          string                 `json:"role"`
	State         string                 `json:"state"`
	Model         string                 `json:"model,omitempty"`
	ModelLabel    string                 `json:"modelLabel,omitempty"`
	Effort        string                 `json:"effort,omitempty"`
	ContextTokens int64                  `json:"contextTokens"`
	CompactAt     int64                  `json:"compactAt"`
	Compactions   int64                  `json:"compactions"`
	Usage         *StatusBarUsageContext `json:"usage,omitempty"`
}

// StatusBarMetricsContext exposes step and turn latency/throughput metrics.
type StatusBarMetricsContext struct {
	TTFTMs              *int64   `json:"ttftMs,omitempty"`
	WaitingFirstTokenMs *int64   `json:"waitingFirstTokenMs,omitempty"`
	TPS                 *float64 `json:"tps,omitempty"`
	LiveTPS             *float64 `json:"liveTps,omitempty"`
	AvgTPS              *float64 `json:"avgTps,omitempty"`
	StepDurationMs      *int64   `json:"stepDurationMs,omitempty"`
	TurnDurationMs      *int64   `json:"turnDurationMs,omitempty"`
	Steps               int      `json:"steps"`
	OutputTokens        int64    `json:"outputTokens"`
	Streaming           bool     `json:"streaming"`
}

// StatusBarChangesContext summarizes workspace diff counts for a thread.
type StatusBarChangesContext struct {
	Files   int `json:"files"`
	Added   int `json:"added"`
	Removed int `json:"removed"`
}

// StatusBarPRContext summarizes the linked pull request of a thread.
type StatusBarPRContext struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Draft  bool   `json:"draft"`
	URL    string `json:"url,omitempty"`
}

// StatusBarThreadContext exposes thread-only fields (nil for coordinator conversations).
type StatusBarThreadContext struct {
	ID          string                   `json:"id"`
	Title       string                   `json:"title"`
	Stage       string                   `json:"stage"`
	Branch      string                   `json:"branch,omitempty"`
	Changes     *StatusBarChangesContext `json:"changes,omitempty"`
	PullRequest *StatusBarPRContext      `json:"pullRequest,omitempty"`
}

// StatusBarContext is the read-only input passed to a status bar provider's Render callback.
type StatusBarContext struct {
	Project      StatusBarProjectContext      `json:"project"`
	Conversation StatusBarConversationContext `json:"conversation"`
	Metrics      *StatusBarMetricsContext     `json:"metrics,omitempty"`
	Thread       *StatusBarThreadContext      `json:"thread,omitempty"`
}

// StatusBarDetailRow is one key-value line in a status bar item's popover.
type StatusBarDetailRow struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
}

// StatusBarDetail describes the structured detail popover for a status bar item.
type StatusBarDetail struct {
	Title string               `json:"title"`
	Rows  []StatusBarDetailRow `json:"rows,omitempty"`
}

// StatusBarAction describes a whitelisted click action on a status bar item.
// Supported kinds: "copy", "refresh", "open_settings", "open_changes", "open_pr".
type StatusBarAction struct {
	Kind  string `json:"kind"`
	Value string `json:"value,omitempty"`
	Label string `json:"label,omitempty"`
}

// StatusBarItem is a single structured item rendered inside a conversation status bar.
type StatusBarItem struct {
	ID        string           `json:"id"`
	Text      string           `json:"text"`
	Tone      string           `json:"tone,omitempty"`
	Dot       bool             `json:"dot,omitempty"`
	Icon      string           `json:"icon,omitempty"`
	Align     string           `json:"align,omitempty"`
	Tooltip   string           `json:"tooltip,omitempty"`
	Detail    *StatusBarDetail `json:"detail,omitempty"`
	Action    *StatusBarAction `json:"action,omitempty"`
	Streaming bool             `json:"streaming,omitempty"`
}

// StatusBarCheckResult reports the outcome of testing a status bar provider's settings.
type StatusBarCheckResult struct {
	OK      bool          `json:"ok"`
	Status  *int          `json:"status,omitempty"`
	Message LocalizedText `json:"message,omitempty"`
}

// StatusBarProvider is the contract used by built-in and external status bar plugins.
type StatusBarProvider struct {
	Kind             string
	Title            LocalizedText
	Description      LocalizedText
	Settings         SettingsSchema
	Scope            string
	CacheScope       string
	MinIntervalSec   int
	Events           []string
	UsesNetwork      bool
	PluginID         string
	Capabilities     StatusBarCapabilities
	ValidateSettings func(map[string]any) error
	Ready            func(map[string]any) bool
	Render           func(context.Context, StatusBarContext, map[string]any) ([]StatusBarItem, error)
	Check            func(context.Context, map[string]any) (StatusBarCheckResult, error)
}

func (provider StatusBarProvider) Info() StatusBarProviderInfo {
	return StatusBarProviderInfo{
		Kind:           provider.Kind,
		Title:          provider.Title,
		Description:    provider.Description,
		Settings:       provider.Settings,
		Scope:          provider.Scope,
		CacheScope:     provider.CacheScope,
		MinIntervalSec: provider.MinIntervalSec,
		Events:         provider.Events,
		UsesNetwork:    provider.UsesNetwork,
		PluginID:       provider.PluginID,
		Capabilities:   provider.Capabilities,
	}
}
