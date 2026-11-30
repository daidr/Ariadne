package plugins

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/sdk"
)

func TestLuaStatusBarPluginLifecycleRenderAndCheck(t *testing.T) {
	t.Parallel()

	host, _ := fixture(t)
	store, err := settings.Open(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}

	var authHeader string
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"remaining":74,"plan":"Pro"}`))
	}))
	defer remote.Close()

	pluginPath := luaFile(t, t.TempDir(), `
return {
	version = 1,
	id = "quota-bar-plugin",
	name = { ["zh-CN"] = "配额状态栏", en = "Quota Status Bar" },
	status_bars = {{
		kind = "quota-bar",
		title = { ["zh-CN"] = "API 配额", en = "API Quota" },
		scope = "all",
		cacheScope = "global",
		minIntervalSec = 30,
		settings = {
			type = "object",
			properties = {
				endpoint = { type = "string", networkOrigin = true, title = { ["zh-CN"] = "接口地址", en = "Endpoint" } },
				token = { type = "string", secret = true, title = { ["zh-CN"] = "令牌", en = "Token" } },
			},
			required = { "endpoint", "token" },
		},
		render = function(ctx, cfg)
			local res = ariadne.http({
				url = cfg.endpoint,
				headers = { ["Authorization"] = "Bearer " .. cfg.token },
			})
			assert(res.status == 200, "unexpected status")
			local body = ariadne.json_decode(res.body)
			return {{
				id = "quota",
				text = body.plan .. " " .. tostring(body.remaining) .. "%",
				tone = "success",
				icon = "sparkles",
				detail = {
					title = "Quota (" .. ctx.project.name .. ")",
					rows = {{ label = "Remaining", value = tostring(body.remaining) .. "%" }},
				},
				action = { kind = "refresh", label = "Refresh" },
			}}
		end,
		check = function(cfg)
			local res = ariadne.http({
				url = cfg.endpoint,
				headers = { ["Authorization"] = "Bearer " .. cfg.token },
			})
			return { ok = res.status == 200, status = res.status, message = { en = "Quota reachable" } }
		end,
	}},
}
`)

	if err := host.AddPath(t.Context(), store, pluginPath); err != nil {
		t.Fatalf("AddPath failed: %v", err)
	}
	records := host.Records()
	if len(records) != 1 || !slices.Equal(records[0].Provides.StatusBars, []string{"quota-bar"}) {
		t.Fatalf("unexpected plugin records: %+v", records)
	}

	reg := host.StatusBars()
	cfg := map[string]any{"endpoint": remote.URL + "/quota", "token": "tok-42"}
	if reg.Ready("quota-bar", map[string]any{}) {
		t.Fatal("expected Ready=false when required fields missing")
	}
	if !reg.Ready("quota-bar", cfg) {
		t.Fatal("expected Ready=true when required fields provided")
	}

	checkRes, err := reg.Check(t.Context(), "quota-bar", cfg)
	if err != nil || !checkRes.OK || checkRes.Status == nil || *checkRes.Status != 200 || checkRes.Message["en"] != "Quota reachable" {
		t.Fatalf("Check failed: res=%+v err=%v", checkRes, err)
	}
	if authHeader != "Bearer tok-42" {
		t.Fatalf("unexpected Authorization header: %q", authHeader)
	}

	provider, ok := reg.Get("quota-bar")
	if !ok {
		t.Fatal("expected quota-bar provider registered")
	}
	if provider.CacheScope != "global" || provider.MinIntervalSec != 30 || !provider.UsesNetwork {
		t.Fatalf("unexpected provider metadata: %+v", provider.Info())
	}
	items, err := provider.Render(t.Context(), sdk.StatusBarContext{
		Project: sdk.StatusBarProjectContext{ID: "prj_1", Name: "Ariadne"},
		Conversation: sdk.StatusBarConversationContext{
			ID:   "thr_1",
			Role: "thread",
		},
	}, cfg)
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if len(items) != 1 || items[0].Text != "Pro 74%" || items[0].Detail == nil || items[0].Detail.Title != "Quota (Ariadne)" {
		t.Fatalf("unexpected rendered items: %+v", items)
	}

	if err := host.RemovePath(t.Context(), store, pluginPath); err != nil {
		t.Fatalf("RemovePath failed: %v", err)
	}
	if _, ok := reg.Get("quota-bar"); ok {
		t.Fatal("status bar provider remained registered after plugin removal")
	}
}
