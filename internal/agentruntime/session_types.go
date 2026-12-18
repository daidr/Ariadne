package agentruntime

import (
	"context"
	"encoding/json"
	"time"

	"github.com/daidr/Ariadne/sdk"
)

type ToolOutput struct {
	Content string      `json:"content"`
	IsError bool        `json:"isError"`
	Images  []sdk.Image `json:"images"`
}
type Usage struct {
	Input, Output int64
	// Non-zero deltas always count. These bits distinguish reported zero from
	// an update that only carried context size, cost or the other counter.
	InputReported, OutputReported               bool
	MissingCache, PartialUsage                  bool
	StepOutput                                  *int64
	ContextInput, Cached, CacheWrite, Reasoning *int64
	CostUSD                                     *float64
}
type Event struct {
	RemoteID                                string
	Type, Text, ID, Name, Arguments, Detail string
	Usage                                   Usage
	StopReason                              string
	StartedAt                               int64
	PreDelivery                             bool
	Retryable, Busy                         bool
	AgentError                              *sdk.AgentError
}
type AgentTools struct {
	Specs []sdk.Tool
	Call  func(context.Context, string, any) ToolOutput
	// CallWithID correlates an RPC with an ordered provider announcement.
	// Only the RPC authorizes execution. The local call ID remains unique.
	CallWithID func(context.Context, string, any, string) ToolOutput
}
type DriverContext struct {
	Settings   map[string]any
	Model      string
	Effort     string
	System     string
	Tools      AgentTools
	Directory  string
	Persistent bool
	Resume     json.RawMessage
	Now        func() time.Time
	Emit       func(Event)
}

// Drivers use the lifetime passed to Start for their process, and the invocation
// context for individual operations. Close must release pending RPC calls.
type Driver interface {
	Start(context.Context) error
	Prompt(context.Context, Input, string) error
	Close(context.Context, bool) error
}
type HistorySeeder interface {
	Seed(context.Context, []sdk.Message) (Input, error)
}
type HistoryBudgeter interface {
	HistoryBudget(system string) int
}
type StatelessHistoryBudgeter interface {
	StatelessHistoryBudget(system string) int
}
type EffortConfigurer interface {
	Configure(context.Context, string) error
}
type Checkpointer interface {
	Checkpoint() (json.RawMessage, error)
}

// StepPreparer is called synchronously right before pre-delivery queue cleanup
// and input/tool-result delivery on a reused session so drivers can fence
// earlier-step message state without racing the tool-call return goroutine.
type StepPreparer interface {
	PrepareStep()
}

// UsageDrainer allows a stateful driver whose billing totals arrive only when
// an active turn ends (such as ACP session/prompt) to hand back unrecorded
// usage settled during Close so the session manager can report it on the next
// step instead of dropping it.
type UsageDrainer interface {
	DrainUsage() *Usage
}
type Kind struct {
	Name            string
	Persistent      bool
	ResumeDirectory bool
	MutableEffort   bool
	Fingerprint     func(sdk.Message) string
	Create          func(DriverContext) (Driver, error)
}

const PlaceNote = "You run through a helper program on the user's own computer. Anything it says about its working directory, shell, operating system or sandbox describes that program, not your workspace: the workspace is wherever your tools run, as described above, and it may be another machine. Read, change and run things only with the tools you were given."

// NativeAgentError wraps an agent driver error with structured diagnostic metadata.
type NativeAgentError struct {
	Err       error
	Detail    *sdk.AgentError
	Retryable bool
}

func (failure *NativeAgentError) Error() string { return failure.Err.Error() }
func (failure *NativeAgentError) Unwrap() error { return failure.Err }
