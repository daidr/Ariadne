package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestProviderHeadersPlainAndSecretVisibility(t *testing.T) {
	store := newStore(t)
	kinds := testModelKinds()

	// 1. Save mixed plain (secret: false) and secret (secret: true / omitted) headers.
	input := Object{
		"providers": []any{
			Object{
				"id":       "p",
				"kind":     "anthropic",
				"settings": Object{"baseUrl": "https://api.example.test", "apiKey": "api-secret"},
				"headers": []any{
					Object{"name": "X-Session-Id", "value": "{{session_id}}", "secret": false},
					Object{"name": "X-Api-Token", "value": "top-secret-token", "secret": true},
					Object{"name": "X-Legacy-Default", "value": "legacy-secret"},
				},
			},
		},
		"models": []any{
			Object{"id": "m", "provider": "p", "model": "claude-test"},
		},
		"roles": Object{"thread": Object{"model": "m"}},
	}
	if _, err := store.UpdateModels(input, kinds); err != nil {
		t.Fatalf("UpdateModels: %v", err)
	}

	public := store.PublicModels(kinds)
	rawPublic, _ := json.Marshal(public)
	if strings.Contains(string(rawPublic), "top-secret-token") || strings.Contains(string(rawPublic), "legacy-secret") {
		t.Fatalf("secret header leaked in PublicModels: %s", string(rawPublic))
	}
	providers := list(public["providers"])
	pView := object(providers[0])
	wantItems := []any{
		Object{"name": "X-Api-Token", "value": "", "secret": true},
		Object{"name": "X-Legacy-Default", "value": "", "secret": true},
		Object{"name": "X-Session-Id", "value": "{{session_id}}", "secret": false},
	}
	if !reflect.DeepEqual(pView["headerItems"], wantItems) {
		t.Fatalf("headerItems = %#v, want %#v", pView["headerItems"], wantItems)
	}

	// 2. ResolvedModel.Request keeps raw values for runtime expansion and strips internal plainHeaders metadata.
	resolved, err := store.ResolveModel("thread", "", "", kinds)
	if err != nil {
		t.Fatalf("ResolveModel: %v", err)
	}
	if _, hasMeta := resolved.Request["plainHeaders"]; hasMeta {
		t.Fatalf("ResolvedModel.Request should not expose plainHeaders: %#v", resolved.Request)
	}
	wantHeaders := Object{
		"X-Api-Token":      "top-secret-token",
		"X-Legacy-Default": "legacy-secret",
		"X-Session-Id":     "{{session_id}}",
	}
	if !reflect.DeepEqual(resolved.Request["headers"], wantHeaders) {
		t.Fatalf("ResolvedModel.Request[headers] = %#v, want %#v", resolved.Request["headers"], wantHeaders)
	}

	// 3. Downgrading a stored secret header to plain without a new value MUST be rejected.
	downgrade := Object{
		"providers": []any{
			Object{
				"id":       "p",
				"kind":     "anthropic",
				"settings": Object{"baseUrl": "https://api.example.test", "apiKey": ""},
				"headers": []any{
					Object{"name": "X-Api-Token", "value": "", "secret": false},
				},
			},
		},
		"models": []any{Object{"id": "m", "provider": "p", "model": "claude-test"}},
		"roles":  Object{"thread": Object{"model": "m"}},
	}
	if _, err := store.UpdateModels(downgrade, kinds); err == nil {
		t.Fatal("expected error when downgrading stored secret header to plain with empty value")
	}

	// 4. Locking an existing plain header without changing its value keeps the value, hides it in PublicModels,
	//    and does not mark the model as wire-changed.
	lockPlain := Object{
		"providers": []any{
			Object{
				"id":       "p",
				"kind":     "anthropic",
				"settings": Object{"baseUrl": "https://api.example.test", "apiKey": ""},
				"headers": []any{
					Object{"name": "X-Session-Id", "value": "{{session_id}}", "secret": true},
					Object{"name": "X-Api-Token", "value": "", "secret": true},
					Object{"name": "X-Legacy-Default", "value": "", "secret": true},
				},
			},
		},
		"models": []any{Object{"id": "m", "provider": "p", "model": "claude-test"}},
		"roles":  Object{"thread": Object{"model": "m"}},
	}
	changed, err := store.UpdateModels(lockPlain, kinds)
	if err != nil {
		t.Fatalf("lockPlain UpdateModels: %v", err)
	}
	if len(changed) != 0 {
		t.Fatalf("visibility-only change should not report changed models, got %#v", changed)
	}
	afterLock, _ := json.Marshal(store.PublicModels(kinds))
	if strings.Contains(string(afterLock), "{{session_id}}") {
		t.Fatalf("locked header value leaked: %s", string(afterLock))
	}

	// 5. DraftProvider supports unsaved draft headers and merges stored secret headers when value is empty.
	draft, err := store.DraftProvider(Object{
		"id":       "p",
		"kind":     "anthropic",
		"settings": Object{"apiKey": ""},
		"headers": []any{
			Object{"name": "X-Api-Token", "value": "", "secret": true},
			Object{"name": "X-Draft-Header", "value": "draft-val", "secret": false},
		},
	}, kinds)
	if err != nil {
		t.Fatalf("DraftProvider: %v", err)
	}
	wantDraftHeaders := Object{
		"X-Api-Token":    "top-secret-token",
		"X-Draft-Header": "draft-val",
	}
	if !reflect.DeepEqual(draft.Headers, wantDraftHeaders) {
		t.Fatalf("draft.Headers = %#v, want %#v", draft.Headers, wantDraftHeaders)
	}
}

func TestLegacyHeadersOnDiskDefaultToSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	legacy := `{
		"models": {
			"providers": [{
				"id": "p",
				"kind": "anthropic",
				"name": "Anthropic",
				"settings": {"baseUrl": "https://api.anthropic.com", "apiKey": "k"},
				"request": {"headers": {"Authorization": "Bearer old-token", "X-Old": "old-val"}}
			}],
			"models": [],
			"roles": {}
		}
	}`
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	public := store.PublicModels(testModelKinds())
	raw, _ := json.Marshal(public)
	if strings.Contains(string(raw), "old-token") || strings.Contains(string(raw), "old-val") {
		t.Fatalf("legacy headers leaked: %s", string(raw))
	}
	pView := object(list(public["providers"])[0])
	wantItems := []any{
		Object{"name": "Authorization", "value": "", "secret": true},
		Object{"name": "X-Old", "value": "", "secret": true},
	}
	if !reflect.DeepEqual(pView["headerItems"], wantItems) {
		t.Fatalf("legacy headerItems = %#v, want %#v", pView["headerItems"], wantItems)
	}
}
