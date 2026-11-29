package requestvars

import (
	"reflect"
	"testing"
)

func TestSessionIDHelpers(t *testing.T) {
	if got := ResearchSessionID("thr_abc", "call_123/foo:bar"); got != "thr_abc-research-call_123-foo-bar" {
		t.Fatalf("ResearchSessionID = %q", got)
	}
	if got := ResearchSessionID("", "call_123"); got != "" {
		t.Fatalf("ResearchSessionID empty conversation = %q", got)
	}
	if got := ResearchSessionID("thr_abc", "///"); got != "thr_abc-research-call" {
		t.Fatalf("ResearchSessionID fallback = %q", got)
	}
	if got := SummarySessionID("crd_1", "trn_9"); got != "crd_1-summary-trn_9" {
		t.Fatalf("SummarySessionID = %q", got)
	}
	if got := SummarySessionID("crd_1", ""); got != "crd_1-summary" {
		t.Fatalf("SummarySessionID empty turn = %q", got)
	}
	if got := SearchSessionID("thr_2", "trn_4"); got != "thr_2-search-trn_4" {
		t.Fatalf("SearchSessionID = %q", got)
	}
	if got := SearchSessionID("", "trn_4"); got != "" {
		t.Fatalf("SearchSessionID empty conversation = %q", got)
	}
}

func TestExpandHeaders(t *testing.T) {
	full := Context{
		SessionID:      "thr_123",
		ConversationID: "thr_123",
		ProjectID:      "prj_456",
		TurnID:         "trn_789",
		Role:           "thread",
		Model:          "claude-sonnet-4-6",
	}

	input := map[string]string{
		"X-Session-Id":  "{{session_id}}",
		"X-Trace":       "ariadne:{{project_id}}:{{conversation_id}}:{{turn_id}}:{{role}}:{{model}}",
		"X-Static":      "plain-value",
		"X-Unknown":     "keep-{{foo_bar}}-{{session_id}}",
		"X-PureUnknown": "{{not_a_var}}",
	}

	got := ExpandHeaders(input, full)
	want := map[string]string{
		"X-Session-Id":  "thr_123",
		"X-Trace":       "ariadne:prj_456:thr_123:trn_789:thread:claude-sonnet-4-6",
		"X-Static":      "plain-value",
		"X-Unknown":     "keep-{{foo_bar}}-thr_123",
		"X-PureUnknown": "{{not_a_var}}",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExpandHeaders(full) = %#v, want %#v", got, want)
	}

	// Empty context (e.g. model catalog listing): headers referencing built-ins are omitted,
	// while static headers and unknown placeholders remain.
	gotEmpty := ExpandHeaders(input, Context{})
	wantEmpty := map[string]string{
		"X-Static":      "plain-value",
		"X-PureUnknown": "{{not_a_var}}",
	}
	if !reflect.DeepEqual(gotEmpty, wantEmpty) {
		t.Fatalf("ExpandHeaders(empty) = %#v, want %#v", gotEmpty, wantEmpty)
	}

	// Control characters in expanded values are stripped and single-pass prevents re-expansion.
	injected := ExpandHeaders(
		map[string]string{
			"X-Safe":        "{{model}}",
			"X-OnlyControl": "{{session_id}}",
		},
		Context{
			Model:     "m1\r\nX-Evil: 1-{{project_id}}",
			ProjectID: "prj_should_not_reexpand",
			SessionID: "\r\n\x00",
		},
	)
	wantInjected := map[string]string{
		"X-Safe": "m1X-Evil: 1-{{project_id}}",
	}
	if !reflect.DeepEqual(injected, wantInjected) {
		t.Fatalf("ExpandHeaders(injected) = %#v, want %#v", injected, wantInjected)
	}

	// All omitted returns nil.
	if res := ExpandHeaders(map[string]string{"X-Session-Id": "{{session_id}}"}, Context{}); res != nil {
		t.Fatalf("ExpandHeaders(all omitted) = %#v, want nil", res)
	}
}

func TestExpandHeadersMap(t *testing.T) {
	got := ExpandHeadersMap(map[string]any{
		"X-Session-Id": "{{session_id}}",
		"X-Static":     "ok",
		"Ignored":      123,
	}, Context{SessionID: "crd_1"})
	want := map[string]string{
		"X-Session-Id": "crd_1",
		"X-Static":     "ok",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExpandHeadersMap = %#v, want %#v", got, want)
	}
}

func TestExpandExtraBody(t *testing.T) {
	template := map[string]any{
		"temperature":      0.2,
		"store":            true,
		"prompt_cache_key": "ariadne-{{session_id}}",
		"metadata": map[string]any{
			"user_id":    "{{session_id}}",
			"project_id": "{{project_id}}",
			"static":     "keep",
		},
		"ephemeral_meta": map[string]any{
			"turn_id": "{{turn_id}}",
		},
		"empty_obj": map[string]any{},
		"empty_arr": []any{},
		"tags":      []any{"ariadne", "{{role}}", "{{unknown}}"},
		"turn_tags": []any{"{{turn_id}}"},
	}

	full := Context{
		SessionID:      "thr_1",
		ConversationID: "thr_1",
		ProjectID:      "prj_2",
		TurnID:         "trn_3",
		Role:           "thread",
		Model:          "gpt-5",
	}
	gotFull := ExpandExtraBody(template, full)
	wantFull := map[string]any{
		"temperature":      0.2,
		"store":            true,
		"prompt_cache_key": "ariadne-thr_1",
		"metadata": map[string]any{
			"user_id":    "thr_1",
			"project_id": "prj_2",
			"static":     "keep",
		},
		"ephemeral_meta": map[string]any{
			"turn_id": "trn_3",
		},
		"empty_obj": map[string]any{},
		"empty_arr": []any{},
		"tags":      []any{"ariadne", "thread", "{{unknown}}"},
		"turn_tags": []any{"trn_3"},
	}
	if !reflect.DeepEqual(gotFull, wantFull) {
		t.Fatalf("ExpandExtraBody(full) = %#v, want %#v", gotFull, wantFull)
	}

	// Mutating output must not affect original template.
	gotFull["metadata"].(map[string]any)["static"] = "mutated"
	if template["metadata"].(map[string]any)["static"] != "keep" {
		t.Fatalf("ExpandExtraBody mutated input template")
	}

	// Missing context (e.g. CheckModel only knows Model): fields referencing empty built-ins
	// are omitted, and parent objects/arrays that become empty are omitted while explicit empty
	// objects/arrays are preserved.
	gotProbe := ExpandExtraBody(template, Context{Model: "gpt-5"})
	wantProbe := map[string]any{
		"temperature": 0.2,
		"store":       true,
		"metadata": map[string]any{
			"static": "keep",
		},
		"empty_obj": map[string]any{},
		"empty_arr": []any{},
		"tags":      []any{"ariadne", "{{unknown}}"},
	}
	if !reflect.DeepEqual(gotProbe, wantProbe) {
		t.Fatalf("ExpandExtraBody(probe) = %#v, want %#v", gotProbe, wantProbe)
	}

	// Completely empty result after pruning returns nil.
	onlyVars := map[string]any{
		"user":     "{{session_id}}",
		"metadata": map[string]any{"turn": "{{turn_id}}"},
	}
	if got := ExpandExtraBody(onlyVars, Context{}); got != nil {
		t.Fatalf("ExpandExtraBody(all omitted) = %#v, want nil", got)
	}
}
