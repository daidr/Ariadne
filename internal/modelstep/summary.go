package modelstep

import (
	"context"
	"errors"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/textutil"
	"github.com/daidr/Ariadne/sdk"
)

type Summary struct {
	OK        bool             `json:"ok"`
	Text      string           `json:"text,omitempty"`
	Reasoning []sdk.Reasoning  `json:"reasoning,omitempty"`
	Usage     *core.TokenUsage `json:"usage,omitempty"`
	Timing    core.CallTiming  `json:"timing,omitempty"`
	Detail    string           `json:"detail,omitempty"`
	Busy      bool             `json:"busy,omitempty"`
}

// Summarise requests a history summary without attaching to a persistent model
// session. By default it sends a tool-free, uncached request; when
// options.PreservePrefix is set, it preserves the caller's tool definitions and
// cache setting so stateless providers can reuse the warm prompt prefix cache.
// Any failed, cut-off, empty, or tool-calling response leaves history intact.
func Summarise(ctx context.Context, provider sdk.ModelProvider, settings map[string]any, request sdk.Request, options Options) (Summary, error) {
	if !options.PreservePrefix {
		request.Tools = []sdk.Tool{}
		request.Cache = new(false)
	}
	request.Conversation = ""
	options.Retries = new(0)
	options.OnInput = nil
	options.OnProgress = nil
	options.Reset = nil
	options.OnRetry = nil
	options.summary = true
	response, err := Request(ctx, provider, settings, request, options)
	if ctx.Err() != nil {
		return Summary{}, ctx.Err()
	}
	if err != nil {
		var failure *Failure
		if errors.As(err, &failure) {
			detail, _ := failure.Localized.Params["detail"].(string)
			return Summary{Detail: detail, Busy: failure.Exhausted != nil}, nil
		}
		return Summary{Detail: err.Error()}, nil
	}
	if response.Cut {
		return Summary{Detail: "the summary was cut off"}, nil
	}
	if len(response.ToolCalls) > 0 {
		return Summary{Detail: "summary attempted tool calls"}, nil
	}
	text := textutil.Trim(response.Text)
	if text == "" {
		return Summary{Detail: "empty summary"}, nil
	}
	return Summary{OK: true, Text: text, Reasoning: response.Reasoning, Usage: response.Usage, Timing: response.Timing}, nil
}
