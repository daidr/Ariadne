package settings

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/daidr/Ariadne/sdk"
)

func TestStatusBarSettingsDefaultsPersistenceAndUnloadedPreservation(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}

	quotaInfo := sdk.StatusBarProviderInfo{
		Kind:  "quota-bar",
		Title: sdk.LocalizedText{"en": "Quota Bar"},
		Scope: "all",
		Settings: sdk.SettingsSchema{
			Properties: map[string]sdk.SettingField{
				"endpoint": {Type: "string"},
				"token":    {Type: "string", Secret: true},
			},
			Required: []string{"endpoint", "token"},
		},
	}

	// Defaults expose all 9 builtins plus any registered plugin appended at the end.
	pub := store.PublicStatusBar([]sdk.StatusBarProviderInfo{quotaInfo}, nil, nil)
	if !pub.Enabled {
		t.Fatal("expected status bar enabled by default")
	}
	if len(pub.Entries) != len(defaultBuiltinStatusBarEntries)+1 {
		t.Fatalf("expected %d entries, got %d", len(defaultBuiltinStatusBarEntries)+1, len(pub.Entries))
	}
	last := pub.Entries[len(pub.Entries)-1]
	if last.ID != "plugin:quota-bar" || !last.Enabled || last.Align != "right" {
		t.Fatalf("unexpected default plugin entry: %+v", last)
	}

	// Update entries, reorder, and save plugin values with a secret.
	err = store.UpdateStatusBar(Object{
		"enabled": true,
		"entries": []any{
			Object{"id": "plugin:quota-bar", "enabled": true, "scope": "thread", "align": "left"},
			Object{"id": "builtin.ttft", "enabled": true, "scope": "all", "align": "left"},
			Object{"id": "builtin.tps", "enabled": false, "scope": "all", "align": "right"},
		},
		"providers": Object{
			"quota-bar": Object{
				"values": Object{
					"endpoint": "https://api.example.com/quota",
					"token":    "sk-secret-1",
				},
			},
		},
	}, []sdk.StatusBarProviderInfo{quotaInfo}, nil)
	if err != nil {
		t.Fatalf("UpdateStatusBar failed: %v", err)
	}

	// Secret is hidden in public view and listed in SecretsSet.
	pub = store.PublicStatusBar([]sdk.StatusBarProviderInfo{quotaInfo}, nil, nil)
	if len(pub.Providers) != 1 {
		t.Fatalf("expected 1 provider view, got %d", len(pub.Providers))
	}
	if pub.Providers[0].Values["endpoint"] != "https://api.example.com/quota" {
		t.Fatalf("unexpected endpoint: %+v", pub.Providers[0].Values)
	}
	if _, leaked := pub.Providers[0].Values["token"]; leaked {
		t.Fatal("secret token leaked into public Values")
	}
	if !slices.Equal(pub.Providers[0].SecretsSet, []string{"token"}) {
		t.Fatalf("unexpected SecretsSet: %+v", pub.Providers[0].SecretsSet)
	}

	// ActiveStatusBarKinds reports enabled loaded plugin.
	active := store.ActiveStatusBarKinds([]sdk.StatusBarProviderInfo{quotaInfo})
	if !slices.Equal(active, []string{"quota-bar"}) {
		t.Fatalf("unexpected active kinds: %+v", active)
	}

	// Saving while quota-bar plugin is temporarily unloaded preserves its saved entry preference.
	err = store.UpdateStatusBar(Object{
		"enabled": true,
		"entries": []any{
			Object{"id": "builtin.ttft", "enabled": true, "scope": "all", "align": "left"},
		},
	}, nil, nil)
	if err != nil {
		t.Fatalf("UpdateStatusBar without plugin failed: %v", err)
	}

	// When quota-bar returns, its enabled=true and scope=thread preferences are retained.
	pub = store.PublicStatusBar([]sdk.StatusBarProviderInfo{quotaInfo}, nil, nil)
	var restored *StatusBarEntryConfig
	for i := range pub.Entries {
		if pub.Entries[i].ID == "plugin:quota-bar" {
			restored = &pub.Entries[i]
			break
		}
	}
	if restored == nil || !restored.Enabled || restored.Scope != "thread" || restored.Align != "left" {
		t.Fatalf("expected unloaded plugin preference preserved, got %+v", restored)
	}

	// Clearing secret with nil removes it, while empty string keeps existing secret.
	err = store.UpdateStatusBar(Object{
		"enabled": true,
		"providers": Object{
			"quota-bar": Object{
				"values": Object{
					"token": "",
				},
			},
		},
	}, []sdk.StatusBarProviderInfo{quotaInfo}, nil)
	if err != nil {
		t.Fatalf("UpdateStatusBar keep secret failed: %v", err)
	}
	if vals := store.StatusBarProviderValues("quota-bar", quotaInfo.Settings); vals["token"] != "sk-secret-1" {
		t.Fatalf("expected empty secret string to keep existing value, got %+v", vals)
	}

	err = store.UpdateStatusBar(Object{
		"enabled": true,
		"providers": Object{
			"quota-bar": Object{
				"values": Object{
					"token": nil,
				},
			},
		},
	}, []sdk.StatusBarProviderInfo{quotaInfo}, nil)
	if err != nil {
		t.Fatalf("UpdateStatusBar clear secret failed: %v", err)
	}
	if vals := store.StatusBarProviderValues("quota-bar", quotaInfo.Settings); vals["token"] != nil {
		t.Fatalf("expected nil secret to clear value, got %+v", vals)
	}

	// Reject unknown plugin entries and invalid scope/align.
	if err := store.UpdateStatusBar(Object{
		"enabled": true,
		"entries": []any{
			Object{"id": "plugin:does-not-exist", "enabled": true, "scope": "all", "align": "left"},
		},
	}, []sdk.StatusBarProviderInfo{quotaInfo}, nil); err == nil {
		t.Fatal("expected unknown plugin entry to be rejected")
	}
}
