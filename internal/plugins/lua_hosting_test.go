package plugins

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/dashboard"
	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/links"
	"github.com/daidr/Ariadne/internal/local"
	"github.com/daidr/Ariadne/internal/models"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/internal/sources"
	"github.com/daidr/Ariadne/sdk"
)

func hostingFixture(t *testing.T) (*Host, Options, *settings.Store) {
	t.Helper()
	store, err := settings.Open(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	options := Options{
		DataRoot:   filepath.Join(t.TempDir(), "plugins"),
		Settings:   store,
		Models:     models.New(),
		Sources:    sources.New(),
		Dashboards: dashboard.New(),
		Links:      links.New(links.Options{}),
	}
	host, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := host.Close(ctx); err != nil {
			t.Error(err)
		}
		options.Dashboards.Close(ctx)
		options.Links.Close()
	})
	return host, options, store
}

func runGitCommand(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=tester@example.test",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=tester@example.test",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func findGitHTTPBackend(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatalf("git --exec-path failed: %v", err)
	}
	execPath := strings.TrimSpace(string(out))
	name := "git-http-backend"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	candidate := filepath.Join(execPath, name)
	if _, err := os.Stat(candidate); err != nil {
		t.Fatalf("git-http-backend not found at %s: %v", candidate, err)
	}
	return candidate
}

func initBareRemoteRepo(t *testing.T, root, relPath, branch string) string {
	t.Helper()
	work := t.TempDir()
	runGitCommand(t, work, "init", "-b", branch)
	if err := os.WriteFile(filepath.Join(work, "README.md"), []byte("hello hosting\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, work, "add", "README.md")
	runGitCommand(t, work, "commit", "-m", "initial commit")

	bare := filepath.Join(root, filepath.FromSlash(relPath)+".git")
	if err := os.MkdirAll(filepath.Dir(bare), 0755); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, root, "clone", "--bare", work, bare)
	runGitCommand(t, bare, "config", "http.receivepack", "true")
	runGitCommand(t, bare, "update-server-info")
	return bare
}

func TestLuaStdlibHTTPTailEnvExecAndSecretRedaction(t *testing.T) {
	t.Setenv("ARIADNE_TEST_LUA_ENV", "  env-secret-value  ")
	t.Setenv("ARIADNE_TEST_LUA_BLANK", "   ")

	var logDownloadAuth string
	var logDownloadPrivateToken string
	var logDownloadCookie string
	logDownload := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logDownloadAuth = r.Header.Get("Authorization")
		logDownloadPrivateToken = r.Header.Get("Private-Token")
		logDownloadCookie = r.Header.Get("Cookie")
		_, _ = io.WriteString(w, strings.Repeat("A", 500)+"TAIL_MARKER_END")
	}))
	defer logDownload.Close()

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/logs/1" {
			http.Redirect(w, r, logDownload.URL+"/raw.log", http.StatusFound)
			return
		}
		http.NotFound(w, r)
	}))
	defer apiServer.Close()

	host, _, store := hostingFixture(t)
	script := fmt.Sprintf(`
local title = { ["zh-CN"] = "工具测试", en = "Stdlib Test" }
return {
	version = 1,
	id = "stdlib-test",
	name = title,
	settings = {
		type = "object",
		properties = {
			secretKey = { type = "string", secret = true, title = title },
		},
	},
	searches = {{
		kind = "stdlib-search",
		title = title,
		settings = {
			type = "object",
			properties = {
				itemToken = { type = "string", secret = true, title = title },
			},
		},
		search = function(query, limit, cfg)
			if query == "redact" then
				local p = ariadne.settings()
				error("leak plugin=" .. (p.secretKey or "") .. " item=" .. (cfg and cfg.itemToken or ""))
			end
			assert(ariadne.url_encode("a/b c+d-_.!~*'()") == "a%%2Fb%%20c%%2Bd-_.!~*'()")
			assert(ariadne.base64_encode("x-access-token:abc") == "eC1hY2Nlc3MtdG9rZW46YWJj")
			assert(ariadne.now() > 1700000000)
			assert(ariadne.env("ARIADNE_TEST_LUA_ENV") == "env-secret-value")
			assert(ariadne.env("ARIADNE_TEST_LUA_BLANK") == nil)
			assert(ariadne.env("ARIADNE_TEST_LUA_MISSING_99999") == nil)

			local missing = ariadne.exec({ "definitely-not-a-real-binary-ariadne-9999" })
			assert(missing == nil)

			local gitVer = ariadne.exec({ "git", "--version" }, { timeoutMs = 5000, env = { ARIADNE_CHILD = "1" } })
			assert(gitVer ~= nil and gitVer.exitCode == 0 and string.find(gitVer.stdout, "git version", 1, true) ~= nil)

			local tailRes = ariadne.http_tail({
				url = %q .. "/logs/1",
				headers = {
					["Authorization"] = "Bearer top-secret",
					["Private-Token"] = "glpat-secret",
					["Cookie"] = "sid=secret",
				},
			}, { limit = 20, followRedirects = true, stripAuthOnCrossOrigin = true })
			assert(tailRes.status == 200)
			return {{ title = tailRes.body, url = %q, snippet = gitVer.stdout }}
		end,
	}},
}
`, apiServer.URL, apiServer.URL)
	path := luaFile(t, t.TempDir(), script)
	if err := host.AddPath(t.Context(), store, path); err != nil {
		t.Fatal(err)
	}
	if _, err := host.SaveSettings(t.Context(), "stdlib-test", map[string]any{"secretKey": "plugin-top-secret-42"}); err != nil {
		t.Fatal(err)
	}

	provider := host.SearchProviders()[0]
	res, err := provider.Execute(t.Context(), map[string]any{"itemToken": "item-top-secret-99"}, sdk.SearchQuery{Query: "check", Limit: 5})
	if err != nil {
		t.Fatalf("stdlib search failed: %v", err)
	}
	if len(res.Results) != 1 || !strings.HasSuffix(res.Results[0].Title, "AAAAATAIL_MARKER_END") || !strings.Contains(res.Results[0].Title, "495 characters cut") {
		t.Fatalf("unexpected http_tail result: %+v", res.Results)
	}
	if logDownloadAuth != "" || logDownloadPrivateToken != "" || logDownloadCookie != "" {
		t.Fatalf("cross-origin redirect leaked auth headers: auth=%q private=%q cookie=%q", logDownloadAuth, logDownloadPrivateToken, logDownloadCookie)
	}

	_, err = provider.Execute(t.Context(), map[string]any{"itemToken": "item-top-secret-99"}, sdk.SearchQuery{Query: "redact", Limit: 5})
	if err == nil {
		t.Fatal("expected error from redact query")
	}
	if strings.Contains(err.Error(), "plugin-top-secret-42") || strings.Contains(err.Error(), "item-top-secret-99") {
		t.Fatalf("error leaked secret values: %v", err)
	}
	if !strings.Contains(err.Error(), "[secret]") {
		t.Fatalf("expected [secret] marker in error, got: %v", err)
	}
}

func TestLuaHostingFullGitHubEquivalentEndToEnd(t *testing.T) {
	t.Setenv("ARIADNE_TEST_GH_TOKEN", "")
	gitBackend := findGitHTTPBackend(t)
	repoRoot := t.TempDir()
	barePath := initBareRemoteRepo(t, repoRoot, "acme/app", "main")

	var logServerAuth atomic.Value
	logServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logServerAuth.Store(r.Header.Get("Authorization"))
		_, _ = io.WriteString(w, strings.Repeat("0123456789", 2500)+"FINAL_FAIL_TRACE")
	}))
	defer logServer.Close()

	var (
		repoCalls   atomic.Int32
		gitAuthHits atomic.Int32
		openedPR    atomic.Bool
		openedBase  atomic.Value
		issueState  atomic.Value
	)
	issueState.Store("open")
	const expectedToken = "ghp_lua_hosting_e2e_token"
	expectedBasic := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+expectedToken))

	var serverURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/git/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != expectedBasic {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		gitAuthHits.Add(1)
		handler := &cgi.Handler{
			Path: gitBackend,
			Env: []string{
				"GIT_PROJECT_ROOT=" + repoRoot,
				"GIT_HTTP_EXPORT_ALL=1",
			},
		}
		cloned := r.Clone(r.Context())
		cloned.URL.Path = strings.TrimPrefix(r.URL.Path, "/git")
		handler.ServeHTTP(w, cloned)
	})
	mux.HandleFunc("/api/repos/acme/app", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+expectedToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		repoCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"default_branch": "main",
			"private":        false,
		})
	})
	mux.HandleFunc("/api/repos/acme/app/pulls", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+expectedToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			var body struct {
				Title string `json:"title"`
				Body  string `json:"body"`
				Head  string `json:"head"`
				Base  string `json:"base"`
				Draft bool   `json:"draft"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			openedBase.Store(body.Base)
			openedPR.Store(true)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number":   12,
				"html_url": "https://github.example.test/acme/app/pull/12",
				"title":    body.Title,
				"state":    "open",
				"draft":    body.Draft,
				"head":     map[string]any{"sha": "deadbeef1234"},
				"base":     map[string]any{"ref": body.Base},
			})
			return
		}
		if !openedPR.Load() {
			_, _ = io.WriteString(w, "[]")
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"number":   12,
			"html_url": "https://github.example.test/acme/app/pull/12",
			"title":    "Add feature",
			"state":    "open",
			"draft":    false,
			"head":     map[string]any{"sha": "deadbeef1234"},
			"base":     map[string]any{"ref": "main"},
		}})
	})
	mux.HandleFunc("/api/repos/acme/app/pulls/12", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"number":        12,
			"html_url":      "https://github.example.test/acme/app/pull/12",
			"title":         "Add feature",
			"state":         "open",
			"draft":         false,
			"mergeable":     false,
			"head":          map[string]any{"sha": "deadbeef1234"},
			"base":          map[string]any{"ref": "main"},
			"user":          map[string]any{"login": "alice"},
			"additions":     15,
			"deletions":     3,
			"changed_files": 2,
			"updated_at":    "2026-12-04T10:00:00Z",
		})
	})
	mux.HandleFunc("/api/repos/acme/app/pulls/12/merge", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			SHA         string `json:"sha"`
			MergeMethod string `json:"merge_method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body.SHA {
		case "deadbeef1234":
			_ = json.NewEncoder(w).Encode(map[string]any{"merged": true, "sha": "merged9999"})
		case "stale":
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"message":"Head branch was modified"}`)
		case "conflict":
			w.WriteHeader(http.StatusMethodNotAllowed)
			_, _ = io.WriteString(w, `{"message":"Pull Request is not mergeable"}`)
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"message":"Protected branch requires review"}`)
		}
	})
	mux.HandleFunc("/api/repos/acme/app/commits/deadbeef1234/check-runs", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"check_runs": []map[string]any{{
				"id":         101,
				"name":       "go test",
				"status":     "completed",
				"conclusion": "failure",
				"html_url":   "https://github.example.test/acme/app/runs/101",
			}},
		})
	})
	mux.HandleFunc("/api/repos/acme/app/actions/jobs/101/logs", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, logServer.URL+"/job-101.log", http.StatusFound)
	})
	mux.HandleFunc("/api/repos/acme/app/actions/jobs/102/logs", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux.HandleFunc("/api/repos/acme/app/check-runs/102", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"output": map[string]any{"title": "Lint", "summary": "2 errors", "text": "unused var"},
		})
	})
	mux.HandleFunc("/api/repos/acme/app/issues", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"number":     7,
			"html_url":   "https://github.example.test/acme/app/issues/7",
			"title":      "Support custom git hosting",
			"state":      issueState.Load().(string),
			"user":       map[string]any{"login": "bob"},
			"labels":     []map[string]any{{"name": "enhancement"}},
			"comments":   1,
			"updated_at": "2026-12-04T09:00:00Z",
		}})
	})
	mux.HandleFunc("/api/repos/acme/app/issues/7", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			var body struct {
				State string `json:"state"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			issueState.Store(body.State)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"number":       7,
			"html_url":     "https://github.example.test/acme/app/issues/7",
			"title":        "Support custom git hosting",
			"state":        issueState.Load().(string),
			"state_reason": "completed",
			"user":         map[string]any{"login": "bob"},
			"labels":       []map[string]any{{"name": "enhancement"}},
			"comments":     1,
			"body":         "Please support custom platforms in Lua.",
			"created_at":   "2026-12-01T09:00:00Z",
			"updated_at":   "2026-12-04T09:00:00Z",
		})
	})
	mux.HandleFunc("/api/repos/acme/app/issues/7/comments", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var body struct {
				Body string `json:"body"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         501,
				"user":       map[string]any{"login": "ariadne"},
				"body":       body.Body,
				"created_at": "2026-12-04T11:00:00Z",
				"html_url":   "https://github.example.test/acme/app/issues/7#issuecomment-501",
			})
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"id":         500,
			"user":       map[string]any{"login": "carol"},
			"body":       "Looks great",
			"created_at": "2026-12-02T09:00:00Z",
			"html_url":   "https://github.example.test/acme/app/issues/7#issuecomment-500",
		}})
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	serverURL = server.URL

	script := fmt.Sprintf(`
local API = %q .. "/api"
local GIT = %q .. "/git"
local WEB = "https://github.example.test"

local function trim(s)
	if type(s) ~= "string" then return "" end
	return (s:gsub("^%%s+", ""):gsub("%%s+$", ""))
end

local function resolveToken(settings)
	if settings and trim(settings.token) ~= "" then return trim(settings.token) end
	if ariadne.settings then
		local p = ariadne.settings()
		if p and trim(p.token) ~= "" then return trim(p.token) end
	end
	return ariadne.env("ARIADNE_TEST_GH_TOKEN")
end

local function apiRequest(settings, method, path, body)
	local headers = { ["Accept"] = "application/vnd.github+json" }
	local token = resolveToken(settings)
	if token then headers["Authorization"] = "Bearer " .. token end
	local req = { url = API .. path, method = method, headers = headers }
	if body ~= nil then
		headers["Content-Type"] = "application/json"
		req.body = ariadne.json_encode(body)
	end
	local res = ariadne.http(req)
	return res
end

local function toPR(item)
	local pr = {
		number = item.number,
		url = item.html_url,
		title = item.title,
		state = item.state,
		draft = item.draft == true,
		conflicted = item.mergeable == false,
		headSha = item.head.sha,
		base = item.base.ref,
	}
	return pr
end

local function toLabels(raw)
	local out = ariadne.array()
	if type(raw) == "table" then
		for _, item in ipairs(raw) do
			if item.name then table.insert(out, item.name) end
		end
	end
	return out
end

local function toIssueSummary(item)
	return {
		number = item.number,
		url = item.html_url,
		title = item.title,
		state = item.state,
		author = item.user and item.user.login or nil,
		labels = toLabels(item.labels),
		comments = item.comments or 0,
		updatedAt = item.updated_at or "",
	}
end

return {
	version = 1,
	id = "lua-github-compat",
	name = { ["zh-CN"] = "Lua GitHub", en = "Lua GitHub" },
	settings = {
		type = "object",
		fieldOrder = { "token" },
		properties = {
			token = { type = "string", secret = true, title = { ["zh-CN"] = "Token", en = "Token" } },
		},
	},
	ready = function(values)
		if values and trim(values.token) ~= "" then return true end
		return ariadne.env("ARIADNE_TEST_GH_TOKEN") ~= nil
	end,
	hostings = {{
		kind = "lua-github",
		title = { ["zh-CN"] = "Lua GitHub 仓库", en = "Lua GitHub repository" },
		linkTitle = { ["zh-CN"] = "Lua GitHub 链接", en = "Lua GitHub links" },
		requiresPluginSettings = true,
		pluginFields = { "token" },
		settings = {
			type = "object",
			fieldOrder = { "repository", "token" },
			required = { "repository" },
			properties = {
				repository = { type = "string", title = { ["zh-CN"] = "仓库", en = "Repository" } },
				token = { type = "string", secret = true, title = { ["zh-CN"] = "访问令牌", en = "Access token" } },
			},
		},
		resolve = function(settings)
			local repo = trim(settings.repository)
			local owner, name = repo:match("^([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)$")
			assert(owner and name, "invalid repository")
			return {
				remoteUrl = GIT .. "/" .. owner .. "/" .. name .. ".git",
				webUrl = WEB .. "/" .. owner .. "/" .. name,
				path = owner .. "/" .. name,
				remote = owner .. "/" .. name,
				repo = { owner = owner, name = name },
			}
		end,
		gitAuth = function(settings)
			local token = resolveToken(settings)
			if not token then return nil end
			return { user = "x-access-token", token = token, ttlSec = 300 }
		end,
		repository = function(settings, resolved)
			local res = apiRequest(settings, "GET", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name)
			assert(res.status == 200, "repository failed: " .. tostring(res.status))
			local body = ariadne.json_decode(res.body)
			return { defaultBranch = body.default_branch, isPublic = not body.private }
		end,
		pullRequestFor = function(settings, resolved, branch)
			local q = ariadne.url_encode(resolved.repo.owner .. ":" .. branch)
			local res = apiRequest(settings, "GET", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/pulls?state=open&head=" .. q)
			assert(res.status == 200)
			local list = ariadne.json_decode(res.body)
			if #list == 0 then return nil end
			return toPR(list[1])
		end,
		pullRequest = function(settings, resolved, number)
			local res = apiRequest(settings, "GET", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/pulls/" .. tostring(number))
			assert(res.status == 200)
			return toPR(ariadne.json_decode(res.body))
		end,
		openPullRequest = function(settings, resolved, input)
			local res = apiRequest(settings, "POST", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/pulls", {
				title = input.title, body = input.body, head = input.branch, base = input.base, draft = input.draft == true,
			})
			assert(res.status == 201)
			return toPR(ariadne.json_decode(res.body))
		end,
		mergePullRequest = function(settings, resolved, number, method, headSha)
			local res = apiRequest(settings, "PUT", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/pulls/" .. tostring(number) .. "/merge", {
				sha = headSha, merge_method = method,
			})
			if res.status == 200 then
				local body = ariadne.json_decode(res.body)
				return { kind = "merged", sha = body.sha }
			elseif res.status == 409 then
				return { kind = "moved" }
			elseif res.status == 405 then
				return { kind = "conflict" }
			else
				local body = ariadne.json_decode(res.body)
				return { kind = "refused", detail = body.message or "refused" }
			end
		end,
		checks = function(settings, resolved, sha)
			local res = apiRequest(settings, "GET", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/commits/" .. sha .. "/check-runs")
			assert(res.status == 200)
			local body = ariadne.json_decode(res.body)
			local out = ariadne.array()
			for _, item in ipairs(body.check_runs or {}) do
				table.insert(out, {
					id = tostring(item.id), name = item.name, status = item.status,
					conclusion = item.conclusion, url = item.html_url,
				})
			end
			return out
		end,
		checkLog = function(settings, resolved, id)
			local headers = { ["Accept"] = "application/vnd.github+json" }
			local token = resolveToken(settings)
			if token then headers["Authorization"] = "Bearer " .. token end
			local res = ariadne.http_tail({
				url = API .. "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/actions/jobs/" .. ariadne.url_encode(id) .. "/logs",
				headers = headers,
			}, { followRedirects = true, stripAuthOnCrossOrigin = true })
			if res.status == 200 then return res.body end
			if res.status == 404 then
				local run = apiRequest(settings, "GET", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/check-runs/" .. ariadne.url_encode(id))
				assert(run.status == 200)
				local out = ariadne.json_decode(run.body).output
				return (out.title or "") .. "\n" .. (out.summary or "") .. "\n" .. (out.text or "")
			end
			error("log status " .. tostring(res.status))
		end,
		issues = function(settings, resolved, query)
			local res = apiRequest(settings, "GET", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/issues")
			assert(res.status == 200)
			local out = ariadne.array()
			for _, item in ipairs(ariadne.json_decode(res.body)) do
				table.insert(out, toIssueSummary(item))
			end
			return out
		end,
		issue = function(settings, resolved, number)
			local res = apiRequest(settings, "GET", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/issues/" .. tostring(number))
			assert(res.status == 200)
			local item = ariadne.json_decode(res.body)
			local commentsRes = apiRequest(settings, "GET", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/issues/" .. tostring(number) .. "/comments")
			assert(commentsRes.status == 200)
			local recent = ariadne.array()
			for _, c in ipairs(ariadne.json_decode(commentsRes.body)) do
				table.insert(recent, {
					id = tostring(c.id), author = c.user and c.user.login or nil,
					body = c.body, createdAt = c.created_at, url = c.html_url,
				})
			end
			local detail = toIssueSummary(item)
			detail.body = item.body or ""
			detail.createdAt = item.created_at or ""
			detail.recent = recent
			return detail
		end,
		commentIssue = function(settings, resolved, number, body)
			local res = apiRequest(settings, "POST", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/issues/" .. tostring(number) .. "/comments", { body = body })
			assert(res.status == 201)
			local c = ariadne.json_decode(res.body)
			return { id = tostring(c.id), author = c.user.login, body = c.body, createdAt = c.created_at, url = c.html_url }
		end,
		setIssueState = function(settings, resolved, number, state, reason)
			local res = apiRequest(settings, "PATCH", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/issues/" .. tostring(number), { state = state, state_reason = reason })
			assert(res.status == 200)
			return toIssueSummary(ariadne.json_decode(res.body))
		end,
		matchLink = function(rawUrl)
			local owner, name, kind, num = rawUrl:match("^https://github%%.example%%.test/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)/(%%a+)/(%%d+)")
			if not owner or (kind ~= "pull" and kind ~= "issues") then return nil end
			return {
				kind = kind == "pull" and "pull-request" or "issue",
				label = owner .. "/" .. name .. "#" .. num,
				reference = "#" .. num,
				repositoryUrl = WEB .. "/" .. owner .. "/" .. name,
			}
		end,
		previewLink = function(rawUrl)
			local owner, name, kind, num = rawUrl:match("^https://github%%.example%%.test/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)/(%%a+)/(%%d+)")
			if not owner or (kind ~= "pull" and kind ~= "issues") then return nil end
			if kind == "pull" then
				local res = apiRequest(nil, "GET", "/repos/" .. owner .. "/" .. name .. "/pulls/" .. num)
				assert(res.status == 200)
				local item = ariadne.json_decode(res.body)
				return {
					kind = "pull-request", repository = owner .. "/" .. name, number = item.number,
					url = item.html_url, title = item.title, state = item.state, draft = item.draft == true,
					conflicted = item.mergeable == false, author = item.user.login,
					additions = item.additions, deletions = item.deletions, changedFiles = item.changed_files,
					at = item.updated_at,
				}
			end
			local res = apiRequest(nil, "GET", "/repos/" .. owner .. "/" .. name .. "/issues/" .. num)
			assert(res.status == 200)
			local item = ariadne.json_decode(res.body)
			return {
				kind = "issue", repository = owner .. "/" .. name, number = item.number,
				url = item.html_url, title = item.title, state = item.state, stateReason = item.state_reason,
				author = item.user.login, labels = toLabels(item.labels), updatedAt = item.updated_at,
			}
		end,
	}},
}
`, serverURL, serverURL)

	host, registries, store := hostingFixture(t)
	pluginFile := luaFile(t, t.TempDir(), script)
	if err := host.AddPath(t.Context(), store, pluginFile); err != nil {
		t.Fatalf("AddPath failed: %v", err)
	}

	// Verify plugin records, auto-injected storageDirectory, and readiness lifecycle.
	records := host.Records()
	if len(records) != 1 || !slices.Equal(records[0].Provides.Contexts, []string{"lua-github"}) || !slices.Equal(records[0].Provides.Links, []string{"lua-github"}) {
		t.Fatalf("unexpected plugin records: %+v", records)
	}
	if host.SettingsReady(t.Context(), "lua-github-compat") {
		t.Fatal("expected SettingsReady=false without token or env")
	}
	defaultStorage := filepath.Join(t.TempDir(), "hosted-default")
	if _, err := host.SaveSettings(t.Context(), "lua-github-compat", map[string]any{
		"token":               expectedToken,
		local.HostedDirectory: defaultStorage,
	}); err != nil {
		t.Fatalf("SaveSettings failed: %v", err)
	}
	if !host.SettingsReady(t.Context(), "lua-github-compat") {
		t.Fatal("expected SettingsReady=true after saving plugin token")
	}

	provider, ok := registries.Sources.Get("lua-github")
	if !ok {
		t.Fatal("lua-github context provider missing")
	}
	if !provider.Info.Hosting || !slices.Equal(provider.Info.Provides, []string{"workspace", "repo", "tracker"}) {
		t.Fatalf("unexpected provider info: %+v", provider.Info)
	}
	if _, hasDir := provider.Info.Settings.Properties[local.HostedDirectory]; !hasDir {
		t.Fatal("expected storageDirectory to be auto-injected into hosting settings")
	}
	if defaults := provider.NewSourceDefaults(); defaults[local.HostedDirectory] != defaultStorage {
		t.Fatalf("unexpected NewSourceDefaults: %+v", defaults)
	}

	// Connect and verify 5-minute repository metadata memoization.
	caps, err := provider.Connect(t.Context(), map[string]any{
		"repository":          "acme/app",
		local.HostedDirectory: defaultStorage,
	})
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer caps.Close()

	branch, err := caps.Repo.DefaultBranch(t.Context())
	if err != nil || branch != "main" {
		t.Fatalf("DefaultBranch = %q, %v", branch, err)
	}
	pub, err := caps.Repo.IsPublic(t.Context())
	if err != nil || !pub {
		t.Fatalf("IsPublic = %v, %v", pub, err)
	}
	if repoCalls.Load() != 1 {
		t.Fatalf("expected 1 cached repository metadata call, got %d", repoCalls.Load())
	}
	if caps.Repo.Objects == nil {
		t.Fatal("expected Git Objects capability for remote workspace pairing")
	}

	// Real git clone -> worktree edit -> commit -> authenticated HTTP push.
	ws, err := caps.Workspace.Open(t.Context(), sdk.WorkspaceRequest{ThreadID: "thr_lua_e2e"})
	if err != nil {
		t.Fatalf("Workspace.Open failed: %v", err)
	}
	content, err := ws.ReadFile(t.Context(), "README.md")
	if err != nil || content != "hello hosting\n" {
		t.Fatalf("ReadFile = %q, %v", content, err)
	}
	if err := ws.WriteFile(t.Context(), "feature.txt", "from lua hosting\n"); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	gitExec := func(args ...string) {
		res, err := ws.ExecFile(t.Context(), append([]string{"git"}, args...), sdk.ExecOptions{
			Timeout: 15 * time.Second,
			Env: map[string]string{
				"GIT_AUTHOR_NAME":     "Tester",
				"GIT_AUTHOR_EMAIL":    "tester@example.test",
				"GIT_COMMITTER_NAME":  "Tester",
				"GIT_COMMITTER_EMAIL": "tester@example.test",
			},
		})
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("workspace git %v failed: err=%v exit=%d stderr=%s", args, err, res.ExitCode, res.Stderr)
		}
	}
	gitExec("add", "feature.txt")
	gitExec("commit", "-m", "add feature")

	threadBranch := local.BranchFor("thr_lua_e2e")
	if _, err := caps.Repo.Push(t.Context(), threadBranch); err != nil {
		t.Fatalf("Repo.Push failed: %v", err)
	}
	if gitAuthHits.Load() < 2 {
		t.Fatalf("expected authenticated git clone and push requests, got %d", gitAuthHits.Load())
	}
	if remoteRef := runGitCommand(t, barePath, "rev-parse", "--verify", "refs/heads/"+threadBranch); remoteRef == "" {
		t.Fatal("pushed branch missing on remote bare repository")
	}

	// Pull Request lifecycle (including auto base branch fill), checks, checkLog (302 strip + 404 fallback), merge outcomes.
	if existing, err := caps.Repo.PullRequestFor(t.Context(), threadBranch); err != nil || existing != nil {
		t.Fatalf("expected no PR yet, got %+v, %v", existing, err)
	}
	pr, err := caps.Repo.OpenPullRequest(t.Context(), sdk.OpenPullRequest{
		Branch: threadBranch,
		Title:  "Add feature",
		Body:   "Automated test",
	})
	if err != nil || pr.Number != 12 || pr.Base != "main" {
		t.Fatalf("OpenPullRequest = %+v, %v", pr, err)
	}
	if gotBase, _ := openedBase.Load().(string); gotBase != "main" {
		t.Fatalf("expected auto-populated base branch 'main', got %q", gotBase)
	}
	foundPR, err := caps.Repo.PullRequestFor(t.Context(), threadBranch)
	if err != nil || foundPR == nil || foundPR.Number != 12 {
		t.Fatalf("PullRequestFor = %+v, %v", foundPR, err)
	}
	detailPR, err := caps.Repo.PullRequest(t.Context(), 12)
	if err != nil || !detailPR.Conflicted || detailPR.HeadSHA != "deadbeef1234" {
		t.Fatalf("PullRequest = %+v, %v", detailPR, err)
	}
	checks, err := caps.Repo.Checks(t.Context(), "deadbeef1234")
	if err != nil || len(checks) != 1 || checks[0].ID != "101" || checks[0].Conclusion == nil || *checks[0].Conclusion != "failure" {
		t.Fatalf("Checks = %+v, %v", checks, err)
	}
	logText, err := caps.Repo.CheckLog(t.Context(), "101")
	if err != nil || !strings.HasPrefix(logText, "[… 5016 characters cut …]\n") || !strings.HasSuffix(logText, "FINAL_FAIL_TRACE") {
		t.Fatalf("CheckLog(101) prefix/suffix mismatch: err=%v head=%q tail=%q", err, logText[:min(len(logText), 48)], logText[max(0, len(logText)-32):])
	}
	if gotAuth, _ := logServerAuth.Load().(string); gotAuth != "" {
		t.Fatalf("CheckLog cross-origin redirect leaked Authorization header: %q", gotAuth)
	}
	fallbackLog, err := caps.Repo.CheckLog(t.Context(), "102")
	if err != nil || !strings.Contains(fallbackLog, "unused var") {
		t.Fatalf("CheckLog(102) fallback = %q, %v", fallbackLog, err)
	}
	for _, tc := range []struct {
		sha  string
		want string
	}{
		{"deadbeef1234", "merged"},
		{"stale", "moved"},
		{"conflict", "conflict"},
		{"protected", "refused"},
	} {
		outcome, err := caps.Repo.MergePullRequest(t.Context(), 12, "squash", tc.sha)
		if err != nil || outcome.Kind != tc.want {
			t.Fatalf("MergePullRequest(%s) = %+v, %v; want %s", tc.sha, outcome, err, tc.want)
		}
	}

	// Issue tracker lifecycle.
	if caps.Tracker == nil {
		t.Fatal("expected Tracker capability")
	}
	issues, err := caps.Tracker.List(t.Context(), sdk.IssueQuery{State: "open"})
	if err != nil || len(issues) != 1 || issues[0].Number != 7 {
		t.Fatalf("Tracker.List = %+v, %v", issues, err)
	}
	issueDetail, err := caps.Tracker.Issue(t.Context(), 7)
	if err != nil || issueDetail.Body == "" || len(issueDetail.Recent) != 1 {
		t.Fatalf("Tracker.Issue = %+v, %v", issueDetail, err)
	}
	comment, err := caps.Tracker.Comment(t.Context(), 7, "Implemented in Lua!")
	if err != nil || comment.ID != "501" || comment.Body != "Implemented in Lua!" {
		t.Fatalf("Tracker.Comment = %+v, %v", comment, err)
	}
	closedIssue, err := caps.Tracker.SetState(t.Context(), 7, "closed", "completed")
	if err != nil || closedIssue.State != "closed" {
		t.Fatalf("Tracker.SetState = %+v, %v", closedIssue, err)
	}

	// Link match & preview for both PR and Issue URLs.
	prURL := "https://github.example.test/acme/app/pull/12"
	prMatch := registries.Links.Summarize([]string{prURL})[prURL]
	if prMatch == nil || prMatch.Kind != "pull-request" || prMatch.Label != "acme/app#12" || prMatch.Reference != "#12" || prMatch.RepositoryURL != "https://github.example.test/acme/app" {
		t.Fatalf("Links.Summarize(pr) = %+v", prMatch)
	}
	prPreview := registries.Links.Preview(t.Context(), prURL)
	if prPreview == nil || prPreview.Kind != "pull-request" || prPreview.Number != 12 || prPreview.Additions == nil || *prPreview.Additions != 15 {
		t.Fatalf("Links.Preview(pr) = %+v", prPreview)
	}
	issueURL := "https://github.example.test/acme/app/issues/7"
	issueMatch := registries.Links.Summarize([]string{issueURL})[issueURL]
	if issueMatch == nil || issueMatch.Kind != "issue" || issueMatch.Reference != "#7" {
		t.Fatalf("Links.Summarize(issue) = %+v", issueMatch)
	}
	issuePreview := registries.Links.Preview(t.Context(), issueURL)
	if issuePreview == nil || issuePreview.Kind != "issue" || issuePreview.StateReason != "completed" {
		t.Fatalf("Links.Preview(issue) = %+v", issuePreview)
	}

	// Clean teardown.
	if err := caps.Close(); err != nil {
		t.Fatalf("caps.Close failed: %v", err)
	}
	if err := host.RemovePath(t.Context(), store, pluginFile); err != nil {
		t.Fatalf("RemovePath failed: %v", err)
	}
	if _, ok := registries.Sources.Get("lua-github"); ok {
		t.Fatal("lua-github source remained registered after unload")
	}
	if registries.Links.Summarize([]string{prURL})[prURL] != nil {
		t.Fatal("lua-github link provider remained registered after unload")
	}
}

func TestLuaHostingMultiInstanceLinksAndLeaseCleanup(t *testing.T) {
	script := `
local title = { ["zh-CN"] = "多实例托管", en = "Multi-instance Git" }
return {
	version = 1,
	id = "multi-git",
	name = title,
	hostings = {{
		kind = "multi-git",
		title = title,
		settings = {
			type = "object",
			required = { "instance", "repository" },
			properties = {
				instance = { type = "string", title = title },
				repository = { type = "string", title = title },
				token = { type = "string", secret = true, title = title },
			},
		},
		resolve = function(cfg)
			local inst = cfg.instance:gsub("/+$", "")
			return {
				remoteUrl = inst .. "/" .. cfg.repository .. ".git",
				webUrl = inst .. "/" .. cfg.repository,
				path = cfg.repository,
				instance = inst,
			}
		end,
		repository = function()
			return { defaultBranch = "main", isPublic = false }
		end,
		matchLink = function(rawUrl, instances)
			for _, inst in ipairs(instances or {}) do
				-- Ensure matchLink NEVER receives secret settings!
				assert(inst.settings == nil, "matchLink received secret settings")
				local prefix = inst.instance .. "/"
				if rawUrl:sub(1, #prefix) == prefix then
					local rest = rawUrl:sub(#prefix + 1)
					local repo, num = rest:match("^(.+)/%-/merge_requests/(%d+)$")
					if repo then
						return {
							kind = "pull-request",
							label = repo .. "!" .. num,
							reference = "!" .. num,
							repositoryUrl = inst.instance .. "/" .. repo,
						}
					end
				end
			end
			return nil
		end,
		previewLink = function(rawUrl, ctx)
			local tokens = {}
			for _, cred in ipairs(ctx.credentials or {}) do
				table.insert(tokens, cred.path .. ":" .. (cred.settings.token or ""))
			end
			return {
				kind = "pull-request",
				repository = "matched",
				number = 9,
				reference = "!9",
				url = rawUrl,
				title = table.concat(tokens, ","),
				state = "open",
				draft = false,
				at = "2026-12-04T00:00:00Z",
			}
		end,
	}},
}
`
	host, registries, store := hostingFixture(t)
	if err := host.AddPath(t.Context(), store, luaFile(t, t.TempDir(), script)); err != nil {
		t.Fatal(err)
	}
	provider, ok := registries.Sources.Get("multi-git")
	if !ok {
		t.Fatal("multi-git missing")
	}

	// Verify SecretsFor isolates different instances.
	secA, err := provider.SecretsFor(map[string]any{"instance": "https://git-a.example.test", "repository": "team/app"})
	if err != nil {
		t.Fatal(err)
	}
	secB, err := provider.SecretsFor(map[string]any{"instance": "https://git-b.example.test/gitlab", "repository": "team/app"})
	if err != nil {
		t.Fatal(err)
	}
	if secA == secB || secA != "https://git-a.example.test" || secB != "https://git-b.example.test/gitlab" {
		t.Fatalf("unexpected SecretsFor values: A=%q B=%q", secA, secB)
	}

	// Before connecting, no instances are registered.
	if registries.Links.Summarize([]string{"https://git-a.example.test/team/app/-/merge_requests/9"})["https://git-a.example.test/team/app/-/merge_requests/9"] != nil {
		t.Fatal("unexpected match before instance lease registration")
	}

	capsA1, err := provider.Connect(t.Context(), map[string]any{
		"instance": "https://git-a.example.test", "repository": "team/other", "token": "tok-a-other",
	})
	if err != nil {
		t.Fatal(err)
	}
	capsA2, err := provider.Connect(t.Context(), map[string]any{
		"instance": "https://git-a.example.test", "repository": "team/app", "token": "tok-a-exact",
	})
	if err != nil {
		t.Fatal(err)
	}
	capsB, err := provider.Connect(t.Context(), map[string]any{
		"instance": "https://git-b.example.test/gitlab", "repository": "team/app", "token": "tok-b-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer capsA1.Close()
	defer capsB.Close()

	urlA := "https://git-a.example.test/team/app/-/merge_requests/9"
	matchA := registries.Links.Summarize([]string{urlA})[urlA]
	if matchA == nil || matchA.Label != "team/app!9" || matchA.Reference != "!9" || matchA.RepositoryURL != "https://git-a.example.test/team/app" {
		t.Fatalf("unexpected matchA: %+v", matchA)
	}
	previewA := registries.Links.Preview(t.Context(), urlA)
	if previewA == nil {
		t.Fatal("expected previewA")
	}
	// Exact repo credential MUST come first, and instance B token MUST NOT leak into instance A preview.
	if previewA.Title != "team/app:tok-a-exact,team/other:tok-a-other" {
		t.Fatalf("unexpected instance A credentials ordering/isolation: %q", previewA.Title)
	}

	// Closing capsA2 immediately removes its lease; closing capsA1 removes instance A completely.
	_ = capsA2.Close()
	_ = capsA1.Close()
	if registries.Links.Summarize([]string{urlA})[urlA] != nil {
		t.Fatal("instance A lease was not cleaned up after Close")
	}
	// Instance B remains active and matches its subpath URL.
	urlB := "https://git-b.example.test/gitlab/team/app/-/merge_requests/9"
	previewB := registries.Links.Preview(t.Context(), urlB)
	if previewB == nil || previewB.Title != "team/app:tok-b-secret" {
		t.Fatalf("unexpected previewB: %+v", previewB)
	}
}

func TestLuaHostingValidationDirectoryGuardAndMinimalFallback(t *testing.T) {
	// 1. matchLink without previewLink is rejected at compile time.
	host, registries, store := hostingFixture(t)
	badPair := luaFile(t, t.TempDir(), `
return {
	version = 1, id = "bad-pair", name = { ["zh-CN"] = "坏" },
	hostings = {{
		kind = "bad-pair", title = { ["zh-CN"] = "坏" },
		resolve = function() return {} end,
		repository = function() return { defaultBranch = "main" } end,
		matchLink = function() return nil end,
	}},
}
`)
	if err := host.AddPath(t.Context(), store, badPair); err == nil {
		t.Fatal("expected compile error for unpaired matchLink")
	} else if known, ok := err.(*domainerr.Error); !ok || !strings.Contains(fmt.Sprint(known.Params["detail"]), "previewLink") {
		t.Fatalf("expected unpaired matchLink detail, got %+v", err)
	}

	// 2. Minimal hosting + top-level validateSettings + source validateSettings + resolve guards + upgraded top-level links.
	script := `
local title = { ["zh-CN"] = "精简托管", en = "Minimal Hosting" }
return {
	version = 1,
	id = "minimal-hosting",
	name = title,
	settings = {
		type = "object",
		properties = {
			defaultInstance = { type = "string", title = title },
		},
	},
	validateSettings = function(values)
		if values.defaultInstance and values.defaultInstance ~= "" and not values.defaultInstance:match("^https?://") then
			return "defaultInstance must start with http:// or https://"
		end
		return true
	end,
	hostings = {{
		kind = "min-git",
		title = title,
			settings = {
				type = "object",
				required = { "repository" },
				properties = {
					repository = { type = "string", title = title },
					note = { type = "string", title = title },
				},
			},
			validateSettings = function(values, previous)
				if previous and previous.repository ~= values.repository then
					return "cannot change repository after creation"
				end
				if values.note and values.note ~= "" and not values.note:match("^[a-z0-9_-]+$") then
					return "invalid note"
				end
				if values.repository == "forbidden" then
					return { ok = false, error = "repository name forbidden" }
				end
				return true
			end,
		resolve = function(cfg)
			if cfg.repository == "try-io" then
				ariadne.http({ url = "http://127.0.0.1/" })
			end
			if cfg.repository == "file-scheme" then
				return { remoteUrl = "file:///tmp/repo.git", webUrl = "https://git.test/a/b", path = "a/b" }
			end
			if cfg.repository == "traversal" then
				return { remoteUrl = "https://git.test/a/b.git", webUrl = "https://git.test/a/b", path = "../escape" }
			end
			return {
				remoteUrl = "http://git.internal.test/" .. cfg.repository .. ".git",
				webUrl = "http://git.internal.test/" .. cfg.repository,
				path = cfg.repository,
			}
		end,
		repository = function()
			return { defaultBranch = "main", isPublic = true }
		end,
	}},
	links = {{
		kind = "custom-tracker-link",
		title = { ["zh-CN"] = "自定义链接", en = "Custom Links" },
		match = function(rawUrl)
			local num = rawUrl:match("^https://tickets%.example%.test/org/app/issues/(%d+)$")
			if num then
				return {
					kind = "issue",
					label = "org/app#" .. num,
					reference = "#" .. num,
					repositoryUrl = "https://tickets.example.test/org/app",
				}
			end
			if rawUrl == "https://tickets.example.test/legacy" then
				return "Legacy label"
			end
			return nil
		end,
		preview = function(rawUrl)
			local num = rawUrl:match("/issues/(%d+)$")
			if num then
				return {
					kind = "issue", repository = "org/app", number = tonumber(num),
					url = rawUrl, title = "Ticket " .. num, state = "open",
				}
			end
			return { url = rawUrl, title = "Legacy item" }
		end,
	}},
}
`
	if err := host.AddPath(t.Context(), store, luaFile(t, t.TempDir(), script)); err != nil {
		t.Fatal(err)
	}

	// Plugin-level validateSettings.
	if _, err := host.SaveSettings(t.Context(), "minimal-hosting", map[string]any{"defaultInstance": "ftp://bad"}); err == nil {
		t.Fatal("expected top-level validateSettings to reject ftp:// URL")
	}
	if _, err := host.SaveSettings(t.Context(), "minimal-hosting", map[string]any{"defaultInstance": "http://git.internal.test"}); err != nil {
		t.Fatalf("expected valid top-level setting to pass, got %v", err)
	}
	// Clearing an optional plugin setting (empty string -> nil) must pass idiomatic Lua truthiness checks without userdata errors.
	if _, err := host.SaveSettings(t.Context(), "minimal-hosting", map[string]any{"defaultInstance": ""}); err != nil {
		t.Fatalf("expected clearing optional top-level setting to pass, got %v", err)
	}
	if _, err := host.SaveSettings(t.Context(), "minimal-hosting", map[string]any{"defaultInstance": nil}); err != nil {
		t.Fatalf("expected explicit nil optional top-level setting to pass, got %v", err)
	}

	provider, ok := registries.Sources.Get("min-git")
	if !ok {
		t.Fatal("min-git missing")
	}
	if !slices.Equal(provider.Info.Provides, []string{"workspace", "repo"}) {
		t.Fatalf("minimal hosting should not advertise tracker, got %v", provider.Info.Provides)
	}
	if err := provider.ValidateSettings(map[string]any{"repository": "forbidden"}, nil); err == nil {
		t.Fatal("expected source validateSettings to reject forbidden repository")
	}
	// First-time source creation (previous == nil) and nil optional fields must map to Lua nil, not truthy userdata.
	if err := provider.ValidateSettings(map[string]any{"repository": "team/minimal", "note": nil}, nil); err != nil {
		t.Fatalf("expected first-time source validateSettings with nil previous and nil optional key to pass, got %v", err)
	}
	if err := provider.ValidateSettings(map[string]any{"repository": "team/other"}, map[string]any{"repository": "team/minimal"}); err == nil {
		t.Fatal("expected source validateSettings to receive previous map and reject repository rename")
	}

	// Resolve safety guards: no I/O in resolve, no file://, no path traversal.
	for _, badRepo := range []string{"try-io", "file-scheme", "traversal"} {
		if _, err := provider.Connect(t.Context(), map[string]any{"repository": badRepo}); err == nil {
			t.Fatalf("expected resolve guard to reject %q", badRepo)
		}
	}

	// Minimal connect supports explicit http:// remote, nil Tracker, and safe empty Checks fallback.
	caps, err := provider.Connect(t.Context(), map[string]any{"repository": "team/minimal"})
	if err != nil {
		t.Fatalf("minimal Connect failed: %v", err)
	}
	defer caps.Close()
	if caps.Tracker != nil {
		t.Fatal("expected Tracker == nil for minimal hosting")
	}
	checks, err := caps.Repo.Checks(t.Context(), "abc123")
	if err != nil || checks == nil || len(checks) != 0 {
		t.Fatalf("expected empty non-nil Checks fallback, got %+v, %v", checks, err)
	}

	// Storage directory change guard: create an existing worktree directory and verify changing storageDirectory is blocked.
	dirA := filepath.Join(t.TempDir(), "store-a")
	dirB := filepath.Join(t.TempDir(), "store-b")
	existingWT := filepath.Join(dirA, "ariadne", "min-git", "worktrees", "team", "minimal", "thr_1")
	if err := os.MkdirAll(existingWT, 0755); err != nil {
		t.Fatal(err)
	}
	err = provider.ValidateSettings(
		map[string]any{"repository": "team/minimal", local.HostedDirectory: dirB},
		map[string]any{"repository": "team/minimal", local.HostedDirectory: dirA},
	)
	if err == nil {
		t.Fatal("expected CheckHostedDirectoryChange to block moving storageDirectory with active worktree")
	}

	// Upgraded top-level links group: rich table match + custom preview kind + backward-compatible string match.
	richURL := "https://tickets.example.test/org/app/issues/88"
	richMatch := registries.Links.Summarize([]string{richURL})[richURL]
	if richMatch == nil || richMatch.Kind != "issue" || richMatch.Label != "org/app#88" || richMatch.Reference != "#88" || richMatch.RepositoryURL != "https://tickets.example.test/org/app" {
		t.Fatalf("unexpected upgraded link match: %+v", richMatch)
	}
	richPreview := registries.Links.Preview(t.Context(), richURL)
	if richPreview == nil || richPreview.Kind != "issue" || richPreview.Number != 88 {
		t.Fatalf("unexpected upgraded link preview: %+v", richPreview)
	}
	legacyURL := "https://tickets.example.test/legacy"
	legacyMatch := registries.Links.Summarize([]string{legacyURL})[legacyURL]
	if legacyMatch == nil || legacyMatch.Kind != "custom-tracker-link" || legacyMatch.Label != "Legacy label" {
		t.Fatalf("unexpected legacy link match: %+v", legacyMatch)
	}
	legacyPreview := registries.Links.Preview(t.Context(), legacyURL)
	if legacyPreview == nil || legacyPreview.Kind != "custom-tracker-link" || legacyPreview.Title != "Legacy item" {
		t.Fatalf("unexpected legacy link preview: %+v", legacyPreview)
	}
}

func TestLuaHostingMultiProviderDirectoryIsolation(t *testing.T) {
	gitBackend := findGitHTTPBackend(t)

	rootAlpha := t.TempDir()
	bareAlpha := initBareRemoteRepo(t, rootAlpha, "owner/repo", "main")
	// Add a distinct marker file on alpha's bare repo.
	seedAlpha := t.TempDir()
	runGitCommand(t, seedAlpha, "clone", bareAlpha, ".")
	if err := os.WriteFile(filepath.Join(seedAlpha, "origin.txt"), []byte("from-alpha\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, seedAlpha, "add", "origin.txt")
	runGitCommand(t, seedAlpha, "commit", "-m", "alpha marker")
	runGitCommand(t, seedAlpha, "push", "origin", "main")

	rootBeta := t.TempDir()
	bareBeta := initBareRemoteRepo(t, rootBeta, "owner/repo", "main")
	seedBeta := t.TempDir()
	runGitCommand(t, seedBeta, "clone", bareBeta, ".")
	if err := os.WriteFile(filepath.Join(seedBeta, "origin.txt"), []byte("from-beta\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, seedBeta, "add", "origin.txt")
	runGitCommand(t, seedBeta, "commit", "-m", "beta marker")
	runGitCommand(t, seedBeta, "push", "origin", "main")

	mux := http.NewServeMux()
	serveGit := func(prefix, projectRoot string) {
		mux.HandleFunc(prefix, func(w http.ResponseWriter, r *http.Request) {
			handler := &cgi.Handler{
				Path: gitBackend,
				Env: []string{
					"GIT_PROJECT_ROOT=" + projectRoot,
					"GIT_HTTP_EXPORT_ALL=1",
				},
			}
			cloned := r.Clone(r.Context())
			cloned.URL.Path = strings.TrimPrefix(r.URL.Path, strings.TrimSuffix(prefix, "/"))
			handler.ServeHTTP(w, cloned)
		})
	}
	serveGit("/alpha/", rootAlpha)
	serveGit("/beta/", rootBeta)
	server := httptest.NewServer(mux)
	defer server.Close()

	script := fmt.Sprintf(`
local titleA = { ["zh-CN"] = "平台 A", en = "Host Alpha" }
local titleB = { ["zh-CN"] = "平台 B", en = "Host Beta" }
local BASE = %q
return {
	version = 1,
	id = "multi-host-plugin",
	name = { ["zh-CN"] = "多托管插件", en = "Multi Hosting Plugin" },
	hostings = {
		{
			kind = "host-alpha",
			title = titleA,
			settings = { type = "object", required = { "repository" }, properties = { repository = { type = "string", title = titleA } } },
			resolve = function(cfg)
				return {
					remoteUrl = BASE .. "/alpha/" .. cfg.repository .. ".git",
					webUrl = BASE .. "/alpha/" .. cfg.repository,
					path = cfg.repository,
				}
			end,
			repository = function() return { defaultBranch = "main", isPublic = false } end,
		},
		{
			kind = "host-beta",
			title = titleB,
			settings = { type = "object", required = { "repository" }, properties = { repository = { type = "string", title = titleB } } },
			resolve = function(cfg)
				return {
					remoteUrl = BASE .. "/beta/" .. cfg.repository .. ".git",
					webUrl = BASE .. "/beta/" .. cfg.repository,
					path = cfg.repository,
				}
			end,
			repository = function() return { defaultBranch = "main", isPublic = false } end,
		},
	},
}
`, server.URL)

	host, registries, store := hostingFixture(t)
	if err := host.AddPath(t.Context(), store, luaFile(t, t.TempDir(), script)); err != nil {
		t.Fatal(err)
	}
	alphaProvider, ok := registries.Sources.Get("host-alpha")
	if !ok {
		t.Fatal("host-alpha missing")
	}
	betaProvider, ok := registries.Sources.Get("host-beta")
	if !ok {
		t.Fatal("host-beta missing")
	}

	// Verify isolation both under default data directory and under a shared custom storageDirectory.
	sharedStorage := t.TempDir()
	for _, tc := range []struct {
		name     string
		settings map[string]any
	}{
		{"defaultDataDir", map[string]any{"repository": "owner/repo"}},
		{"sharedStorageDir", map[string]any{"repository": "owner/repo", local.HostedDirectory: sharedStorage}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capsA, err := alphaProvider.Connect(t.Context(), tc.settings)
			if err != nil {
				t.Fatalf("alpha Connect failed: %v", err)
			}
			defer capsA.Close()
			capsB, err := betaProvider.Connect(t.Context(), tc.settings)
			if err != nil {
				t.Fatalf("beta Connect failed: %v", err)
			}
			defer capsB.Close()

			wsA, err := capsA.Workspace.Open(t.Context(), sdk.WorkspaceRequest{ThreadID: "thr_" + tc.name})
			if err != nil {
				t.Fatalf("alpha Open failed: %v", err)
			}
			wsB, err := capsB.Workspace.Open(t.Context(), sdk.WorkspaceRequest{ThreadID: "thr_" + tc.name})
			if err != nil {
				t.Fatalf("beta Open failed: %v", err)
			}
			gotA, err := wsA.ReadFile(t.Context(), "origin.txt")
			if err != nil || gotA != "from-alpha\n" {
				t.Fatalf("alpha origin.txt = %q, %v", gotA, err)
			}
			gotB, err := wsB.ReadFile(t.Context(), "origin.txt")
			if err != nil || gotB != "from-beta\n" {
				t.Fatalf("beta origin.txt = %q, %v", gotB, err)
			}
		})
	}
}

func TestLuaCredentialCacheCallerCancellationCloseAndExpiry(t *testing.T) {
	// 1. Canceling the first caller must not cancel the shared in-flight load for other callers.
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	cache := newLuaCredentialCache(func(ctx context.Context) (*local.GitCredential, time.Duration, error) {
		n := calls.Add(1)
		if n == 1 {
			close(started)
			select {
			case <-release:
				return &local.GitCredential{Bearer: "shared-token"}, 50 * time.Millisecond, nil
			case <-ctx.Done():
				return nil, 0, ctx.Err()
			}
		}
		return &local.GitCredential{Bearer: "refreshed-token"}, time.Minute, nil
	})
	defer cache.Close()

	ctx1, cancel1 := context.WithCancel(t.Context())
	err1Ch := make(chan error, 1)
	go func() {
		_, err := cache.Get(ctx1)
		err1Ch <- err
	}()
	<-started

	res2Ch := make(chan *local.GitCredential, 1)
	err2Ch := make(chan error, 1)
	go func() {
		cred, err := cache.Get(t.Context())
		if err != nil {
			err2Ch <- err
			return
		}
		res2Ch <- cred
	}()
	// Give caller 2 a moment to join inFlight, then cancel caller 1.
	time.Sleep(15 * time.Millisecond)
	cancel1()
	if err := <-err1Ch; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller 1 expected context.Canceled, got %v", err)
	}
	close(release)
	select {
	case err := <-err2Ch:
		t.Fatalf("caller 2 failed after caller 1 canceled: %v", err)
	case cred := <-res2Ch:
		if cred == nil || cred.Bearer != "shared-token" {
			t.Fatalf("caller 2 got unexpected credential: %+v", cred)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("caller 2 timed out")
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 coalesced load, got %d", calls.Load())
	}

	// 2. TTL expiry automatically clears the cached credential and triggers a refresh on next Get.
	time.Sleep(80 * time.Millisecond)
	if len(cache.Redactions()) != 0 {
		t.Fatalf("expected expired credential to be cleared from memory, got %v", cache.Redactions())
	}
	refreshed, err := cache.Get(t.Context())
	if err != nil || refreshed == nil || refreshed.Bearer != "refreshed-token" {
		t.Fatalf("expected refreshed credential after TTL expiry, got %+v, %v", refreshed, err)
	}

	// 3. Close() cancels an in-flight refresh and waits for the goroutine to exit.
	closeStarted := make(chan struct{})
	loadExited := atomic.Bool{}
	closingCache := newLuaCredentialCache(func(ctx context.Context) (*local.GitCredential, time.Duration, error) {
		close(closeStarted)
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond)
		loadExited.Store(true)
		return nil, 0, ctx.Err()
	})
	getDone := make(chan error, 1)
	go func() {
		_, err := closingCache.Get(t.Context())
		getDone <- err
	}()
	<-closeStarted
	if err := closingCache.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}
	if !loadExited.Load() {
		t.Fatal("Close returned before in-flight credential load exited")
	}
	if err := <-getDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected in-flight caller to see context.Canceled after Close, got %v", err)
	}
	if _, err := closingCache.Get(t.Context()); err == nil {
		t.Fatal("expected Get after Close to fail")
	}
}

func TestLuaHostingReservedStorageDirectoryFieldValidation(t *testing.T) {
	badScripts := []struct {
		name   string
		script string
	}{
		{
			name: "hosting missing directory flag",
			script: `return {
				version = 1, id = "bad-dir-1", name = { ["zh-CN"] = "坏" },
				hostings = {{
					kind = "bad-dir-1", title = { ["zh-CN"] = "坏" },
					settings = { type = "object", properties = {
						storageDirectory = { type = "string", title = { ["zh-CN"] = "目录" } },
					}},
					resolve = function() return {} end,
					repository = function() return { defaultBranch = "main" } end,
				}},
			}`,
		},
		{
			name: "hosting secret storageDirectory",
			script: `return {
				version = 1, id = "bad-dir-2", name = { ["zh-CN"] = "坏" },
				hostings = {{
					kind = "bad-dir-2", title = { ["zh-CN"] = "坏" },
					settings = { type = "object", properties = {
						storageDirectory = { type = "string", directory = true, secret = true, title = { ["zh-CN"] = "目录" } },
					}},
					resolve = function() return {} end,
					repository = function() return { defaultBranch = "main" } end,
				}},
			}`,
		},
		{
			name: "hosting default value on storageDirectory",
			script: `return {
				version = 1, id = "bad-dir-3", name = { ["zh-CN"] = "坏" },
				hostings = {{
					kind = "bad-dir-3", title = { ["zh-CN"] = "坏" },
					settings = { type = "object", properties = {
						storageDirectory = { type = "string", directory = true, default = "/tmp/git", title = { ["zh-CN"] = "目录" } },
					}},
					resolve = function() return {} end,
					repository = function() return { defaultBranch = "main" } end,
				}},
			}`,
		},
		{
			name: "top-level non-string storageDirectory",
			script: `return {
				version = 1, id = "bad-dir-4", name = { ["zh-CN"] = "坏" },
				settings = { type = "object", properties = {
					storageDirectory = { type = "number", title = { ["zh-CN"] = "目录" } },
				}},
				hostings = {{
					kind = "bad-dir-4", title = { ["zh-CN"] = "坏" },
					resolve = function() return {} end,
					repository = function() return { defaultBranch = "main" } end,
				}},
			}`,
		},
	}

	for _, tc := range badScripts {
		t.Run(tc.name, func(t *testing.T) {
			host, _, store := hostingFixture(t)
			err := host.AddPath(t.Context(), store, luaFile(t, t.TempDir(), tc.script))
			if err == nil {
				t.Fatalf("expected compile error for %s", tc.name)
			}
			known, ok := err.(*domainerr.Error)
			if !ok || !strings.Contains(fmt.Sprint(known.Params["detail"]), local.HostedDirectory) {
				t.Fatalf("expected storageDirectory error detail for %s, got %+v", tc.name, err)
			}
		})
	}

	// Valid custom storageDirectory title/description with directory=true is accepted.
	host, registries, store := hostingFixture(t)
	validScript := `return {
		version = 1, id = "good-dir", name = { ["zh-CN"] = "好" },
		settings = { type = "object", properties = {
			storageDirectory = { type = "string", directory = true, title = { ["zh-CN"] = "自定义默认目录" } },
		}},
		hostings = {{
			kind = "good-dir", title = { ["zh-CN"] = "好" },
			settings = { type = "object", properties = {
				repository = { type = "string", title = { ["zh-CN"] = "仓库" } },
				storageDirectory = { type = "string", directory = true, title = { ["zh-CN"] = "自定义仓库目录" } },
			}},
			resolve = function() return {} end,
			repository = function() return { defaultBranch = "main" } end,
		}},
	}`
	if err := host.AddPath(t.Context(), store, luaFile(t, t.TempDir(), validScript)); err != nil {
		t.Fatalf("expected valid customized storageDirectory to load, got %v", err)
	}
	provider, ok := registries.Sources.Get("good-dir")
	if !ok || provider.Info.Settings.Properties[local.HostedDirectory].Title["zh-CN"] != "自定义仓库目录" {
		t.Fatalf("expected customized storageDirectory field to be preserved, got %+v", provider.Info.Settings.Properties[local.HostedDirectory])
	}
}
