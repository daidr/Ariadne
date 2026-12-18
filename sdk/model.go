// Package sdk defines the native backend's provider contracts. Context
// cancellation belongs to each invocation, while Conversation identifies a
// persistent model session independently of the currently running turn.
package sdk

import "context"

type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type Image struct {
	MIME string `json:"mime"`
	Data string `json:"data"`
}

type Reasoning struct {
	Text      string `json:"text"`
	Signature string `json:"signature,omitempty"`
	Redacted  bool   `json:"redacted,omitempty"`
}

type Message struct {
	Role       string      `json:"role"`
	Content    string      `json:"content"`
	Images     []Image     `json:"images,omitempty"`
	ToolCalls  []ToolCall  `json:"toolCalls,omitempty"`
	Reasoning  []Reasoning `json:"reasoning,omitempty"`
	ToolCallID string      `json:"toolCallId,omitempty"`
	IsError    bool        `json:"isError,omitempty"`
}

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type Request struct {
	Model        string            `json:"model"`
	Messages     []Message         `json:"messages"`
	Tools        []Tool            `json:"tools"`
	Effort       string            `json:"effort,omitempty"`
	Cache        *bool             `json:"cache,omitempty"`
	MaxTokens    int64             `json:"maxTokens,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	ExtraBody    map[string]any    `json:"extraBody,omitempty"`
	Conversation string            `json:"conversation,omitempty"`
	Native       *NativeInput      `json:"-"`
}

// NativeInput is local to one invocation. ImageKeys and LoadImages use the
// indices of Messages, including the optional system message. The session
// compares immutable attachment identities before loading the delivered suffix.
type NativeInput struct {
	ImageKeys  [][]string
	LoadImages func(context.Context, int) []Message
	// Refuse a cold replay until the caller has compacted an oversized history.
	RequireResume bool
}

type Part struct {
	Type         string `json:"type"`
	Text         string `json:"text,omitempty"`
	ID           string `json:"id,omitempty"`
	Name         string `json:"name,omitempty"`
	Arguments    string `json:"arguments,omitempty"`
	Call         *int   `json:"call,omitempty"`
	Signature    string `json:"signature,omitempty"`
	Redacted     bool   `json:"redacted,omitempty"`
	StartedAt    int64  `json:"startedAt,omitempty"`
	FinishedAt   int64  `json:"finishedAt,omitempty"`
	Input        *int64 `json:"input,omitempty"`
	Output       *int64 `json:"output,omitempty"`
	StepOutput   *int64 `json:"stepOutput,omitempty"`
	ContextInput *int64 `json:"contextInput,omitempty"`
	// A merged bill can have known counts on both sides but still be incomplete.
	PartialUsage bool `json:"partialUsage,omitempty"`
	// An aggregate can have known cache hits but incomplete coverage.
	MissingCache bool        `json:"missingCache,omitempty"`
	Cached       *int64      `json:"cached,omitempty"`
	CacheWrite   *int64      `json:"cacheWrite,omitempty"`
	Reasoning    *int64      `json:"reasoning,omitempty"`
	CostUSD      *float64    `json:"costUsd,omitempty"`
	Reason       string      `json:"reason,omitempty"`
	Error        string      `json:"error,omitempty"`
	Retryable    bool        `json:"retryable,omitempty"`
	RetryAfterMS *int64      `json:"retryAfterMs,omitempty"`
	Busy         bool        `json:"busy,omitempty"`
	AgentError   *AgentError `json:"agentError,omitempty"`
}

// AgentError describes a native agent or protocol failure without wire payloads.
type AgentError struct {
	Operation       string `json:"operation"`
	Executable      string `json:"executable,omitempty"`
	Name            string `json:"name,omitempty"`
	Version         string `json:"version,omitempty"`
	ProtocolVersion int    `json:"protocolVersion,omitempty"`
	SessionMethod   string `json:"sessionMethod,omitempty"`
	RPCCode         *int   `json:"rpcCode,omitempty"`
	RPCData         string `json:"rpcData,omitempty"`
	StopReason      string `json:"stopReason,omitempty"`
	Stderr          string `json:"stderr,omitempty"`
}

func WithExtraBody(body, extra map[string]any) map[string]any {
	for key, value := range extra {
		switch key {
		case "model", "messages", "tools", "stream", "system":
			continue
		}
		body[key] = value
	}
	return body
}

type SearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

type SearchRequest struct {
	Model   string            `json:"model"`
	Query   string            `json:"query"`
	Limit   int               `json:"limit"`
	Headers map[string]string `json:"headers,omitempty"`
}

type SearchUsage struct {
	Input  *int64 `json:"input,omitempty"`
	Output *int64 `json:"output,omitempty"`
	// As in Part, a reported zero is distinct from an absent counter.
	Cached     *int64 `json:"cached,omitempty"`
	CacheWrite *int64 `json:"cacheWrite,omitempty"`
}

type SearchAnswer struct {
	Text    string         `json:"text"`
	Sources []SearchResult `json:"sources"`
	Usage   *SearchUsage   `json:"usage,omitempty"`
}

func SearchAsk(query string) string {
	return "Search the web for the query below, once or twice, and report what the pages say that bears on it: the facts, with names, numbers, versions and dates, each cited to its page. At most 300 words, in the language of the query. No advice and no questions back; where the results do not answer it, say so.\n\nQuery: " + query
}
