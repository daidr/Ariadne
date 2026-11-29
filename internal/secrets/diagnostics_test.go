package secrets

import (
	"slices"
	"strings"
	"testing"
)

func TestConfiguredValuesSkipsPlainNonSensitiveHeaders(t *testing.T) {
	config := map[string]any{
		"models": map[string]any{
			"providers": []any{
				map[string]any{
					"id":   "p-mixed",
					"kind": "anthropic",
					"request": map[string]any{
						"headers": map[string]any{
							"X-Client":      "ariadne",
							"X-Format":      "json",
							"X-Session-Id":  "{{session_id}}",
							"X-Gateway-Key": "gw-secret-1234",
							"Authorization": "Bearer plain-auth-token",
							"X-Api-Key":     "plain-api-key-val",
							"Cookie":        "session=cookie-secret",
						},
						"plainHeaders": []any{
							"X-Client",
							"X-Format",
							"X-Session-Id",
							"Authorization",
							"X-Api-Key",
							"Cookie",
						},
					},
				},
				map[string]any{
					"id":   "p-legacy",
					"kind": "openai-compatible",
					"request": map[string]any{
						"headers": map[string]any{
							"X-Legacy": "legacy-secret-val",
						},
					},
				},
				map[string]any{
					"id":   "p-string-slice",
					"kind": "openai-compatible",
					"request": map[string]any{
						"headers": map[string]any{
							"X-Source": "desktop-app",
							"X-Secret": "slice-secret-val",
						},
						"plainHeaders": []string{"X-Source"},
					},
				},
			},
		},
		"mcp": map[string]any{
			"servers": []any{
				map[string]any{
					"id": "remote",
					"headers": map[string]any{
						"X-Mcp-Header": "mcp-secret-val",
					},
				},
			},
		},
	}

	values := ConfiguredValues(config)

	for _, mustExclude := range []string{"ariadne", "json", "{{session_id}}", "desktop-app"} {
		if slices.Contains(values, mustExclude) {
			t.Fatalf("plain non-sensitive header value %q should not be collected: %#v", mustExclude, values)
		}
	}
	for _, mustInclude := range []string{
		"gw-secret-1234",
		"Bearer plain-auth-token",
		"plain-api-key-val",
		"session=cookie-secret",
		"legacy-secret-val",
		"slice-secret-val",
		"mcp-secret-val",
	} {
		if !slices.Contains(values, mustInclude) {
			t.Fatalf("expected sensitive header value %q in ConfiguredValues, got %#v", mustInclude, values)
		}
	}

	redactor := NewDiagnosticRedactor(values)
	sample := "ariadne json {{session_id}} desktop-app gw-secret-1234 plain-api-key-val legacy-secret-val"
	redacted := redactor.Text(sample)
	for _, keep := range []string{"ariadne", "json", "{{session_id}}", "desktop-app"} {
		if !strings.Contains(redacted, keep) {
			t.Fatalf("plain text %q was unexpectedly redacted: %q", keep, redacted)
		}
	}
	for _, hide := range []string{"gw-secret-1234", "plain-api-key-val", "legacy-secret-val"} {
		if strings.Contains(redacted, hide) {
			t.Fatalf("secret %q leaked in redacted output: %q", hide, redacted)
		}
	}
}
