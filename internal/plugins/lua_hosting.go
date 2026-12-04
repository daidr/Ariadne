package plugins

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/hostinghttp"
	"github.com/daidr/Ariadne/internal/local"
	"github.com/daidr/Ariadne/internal/secrets"
	"github.com/daidr/Ariadne/internal/textutil"
	"github.com/daidr/Ariadne/sdk"
	lua "github.com/yuin/gopher-lua"
)

const (
	defaultLuaGitAuthTTL = 5 * time.Minute
	maxLuaGitAuthTTL     = 30 * time.Minute
	maxLuaHostingChecks  = 500
	maxLuaCheckLogUnits  = 20_000
	maxLuaLinkConcurrent = 128
	maxLuaInstances      = 128
	maxLuaInstanceLeases = 4096
)

type luaHostingResolved struct {
	RemoteURL    string   `json:"remoteUrl"`
	WebURL       string   `json:"webUrl"`
	Path         string   `json:"path"`
	Remote       string   `json:"remote"`
	IssuesWebURL string   `json:"issuesWebUrl"`
	Namespace    []string `json:"namespace"`
	Instance     string   `json:"instance"`
	Repo         any      `json:"repo"`
}

func (resolved luaHostingResolved) toMap() map[string]any {
	out := map[string]any{
		"remoteUrl":    resolved.RemoteURL,
		"webUrl":       resolved.WebURL,
		"path":         resolved.Path,
		"remote":       resolved.Remote,
		"issuesWebUrl": resolved.IssuesWebURL,
		"instance":     resolved.Instance,
	}
	if len(resolved.Namespace) > 0 {
		out["namespace"] = slices.Clone(resolved.Namespace)
	}
	if resolved.Repo != nil {
		out["repo"] = resolved.Repo
	}
	return out
}

type luaHostingRepoMeta struct {
	DefaultBranch string `json:"defaultBranch"`
	IsPublic      bool   `json:"isPublic"`
}

type luaGitAuth struct {
	User    string            `json:"user"`
	Token   string            `json:"token"`
	Bearer  string            `json:"bearer"`
	Headers map[string]string `json:"headers"`
	Redact  []string          `json:"redact"`
	TTLSec  *int              `json:"ttlSec"`
}

func validHostingURL(raw string) (*url.URL, string, bool) {
	trimmed := textutil.Trim(raw)
	if trimmed == "" || len(trimmed) > 2048 || strings.ContainsAny(trimmed, "\r\n\x00") {
		return nil, "", false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || httpOrigin(parsed) == "" {
		return nil, "", false
	}
	return parsed, trimmed, true
}

func canonicalInstanceURL(address *url.URL) string {
	scheme := strings.ToLower(address.Scheme)
	host := strings.ToLower(address.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := address.Port()
	if port != "" && !(scheme == "https" && port == "443") && !(scheme == "http" && port == "80") {
		host += ":" + port
	}
	base := scheme + "://" + host
	path := strings.TrimRight(address.Path, "/")
	if path != "" && path != "/" {
		base += path
	}
	return base
}

func canonicalOriginURL(address *url.URL) string {
	copyURL := *address
	copyURL.Path = ""
	copyURL.RawPath = ""
	copyURL.RawQuery = ""
	copyURL.Fragment = ""
	return canonicalInstanceURL(&copyURL)
}

func validHostingSegment(segment string) bool {
	if segment == "" || segment == "." || segment == ".." || len(segment) > 128 {
		return false
	}
	for _, r := range segment {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\\:*?"<>|`, r) {
			return false
		}
	}
	return true
}

func validHostingPath(path string) (string, bool) {
	trimmed := strings.Trim(textutil.Trim(path), "/")
	if trimmed == "" || len(trimmed) > 512 {
		return "", false
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) > 16 {
		return "", false
	}
	for _, part := range parts {
		if !validHostingSegment(part) {
			return "", false
		}
	}
	return trimmed, true
}

func normalizeResolvedHosting(raw luaHostingResolved) (luaHostingResolved, error) {
	_, remoteURL, ok := validHostingURL(raw.RemoteURL)
	if !ok {
		return luaHostingResolved{}, errors.New("hosting resolve must return a valid http or https remoteUrl without credentials")
	}
	parsedWeb, webURL, ok := validHostingURL(raw.WebURL)
	if !ok {
		return luaHostingResolved{}, errors.New("hosting resolve must return a valid http or https webUrl without credentials")
	}
	webURL = strings.TrimRight(webURL, "/")
	path, ok := validHostingPath(raw.Path)
	if !ok {
		return luaHostingResolved{}, errors.New("hosting resolve returned an invalid repository path")
	}
	if len(raw.Namespace) > 8 {
		return luaHostingResolved{}, errors.New("hosting resolve namespace has too many segments")
	}
	namespace := make([]string, 0, len(raw.Namespace))
	for _, seg := range raw.Namespace {
		seg = textutil.Trim(seg)
		if !validHostingSegment(seg) {
			return luaHostingResolved{}, errors.New("hosting resolve returned an invalid namespace segment")
		}
		namespace = append(namespace, seg)
	}
	remote := textutil.Trim(raw.Remote)
	if remote == "" {
		remote = path
	}
	if len(remote) > 512 || strings.ContainsAny(remote, "\r\n\x00") {
		return luaHostingResolved{}, errors.New("hosting resolve returned an invalid remote name")
	}
	issuesWebURL := textutil.Trim(raw.IssuesWebURL)
	if issuesWebURL == "" {
		issuesWebURL = webURL + "/issues"
	} else {
		_, normalizedIssues, ok := validHostingURL(issuesWebURL)
		if !ok {
			return luaHostingResolved{}, errors.New("hosting resolve returned an invalid issuesWebUrl")
		}
		issuesWebURL = strings.TrimRight(normalizedIssues, "/")
	}
	instance := textutil.Trim(raw.Instance)
	if instance == "" {
		instance = canonicalOriginURL(parsedWeb)
	} else {
		parsedInst, _, ok := validHostingURL(instance)
		if !ok || parsedInst.RawQuery != "" || parsedInst.ForceQuery || parsedInst.Fragment != "" {
			return luaHostingResolved{}, errors.New("hosting resolve returned an invalid instance URL")
		}
		instance = canonicalInstanceURL(parsedInst)
	}
	return luaHostingResolved{
		RemoteURL:    remoteURL,
		WebURL:       webURL,
		Path:         path,
		Remote:       remote,
		IssuesWebURL: issuesWebURL,
		Namespace:    namespace,
		Instance:     instance,
		Repo:         raw.Repo,
	}, nil
}

func (program *luaProgram) resolveHosting(provider luaProvider, settings map[string]any) (luaHostingResolved, error) {
	var raw luaHostingResolved
	clean := cleanLuaSettings(settings)
	if err := program.result(context.Background(), provider, "resolve", clean, &raw, clean); err != nil {
		return luaHostingResolved{}, err
	}
	return normalizeResolvedHosting(raw)
}

func cloneSettingsMap(values map[string]any) map[string]any {
	clean := cleanLuaSettings(values)
	if len(clean) == 0 {
		return map[string]any{}
	}
	data, err := json.Marshal(clean)
	if err != nil {
		return clean
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil || out == nil {
		return clean
	}
	return cleanLuaSettings(out)
}

func cloneGitCredential(cred *local.GitCredential) *local.GitCredential {
	if cred == nil {
		return nil
	}
	out := &local.GitCredential{
		User:   cred.User,
		Token:  cred.Token,
		Bearer: cred.Bearer,
	}
	if len(cred.Headers) > 0 {
		out.Headers = maps.Clone(cred.Headers)
	}
	if len(cred.Redact) > 0 {
		out.Redact = slices.Clone(cred.Redact)
	}
	return out
}

type luaCredentialCache struct {
	mu       sync.Mutex
	life     context.Context
	cancel   context.CancelFunc
	closed   bool
	cached   bool
	gen      uint64
	cred     *local.GitCredential
	timer    *time.Timer
	inFlight *luaCredentialLoad
	jobs     sync.WaitGroup
	done     chan struct{}
	load     func(context.Context) (*local.GitCredential, time.Duration, error)
}

type luaCredentialLoad struct {
	done chan struct{}
	cred *local.GitCredential
	err  error
}

func safeCredentialLoad(ctx context.Context, load func(context.Context) (*local.GitCredential, time.Duration, error)) (cred *local.GitCredential, ttl time.Duration, err error) {
	defer func() {
		if recover() != nil {
			cred = nil
			ttl = 0
			err = errors.New("hosting credential lookup failed")
		}
	}()
	return load(ctx)
}

func newLuaCredentialCache(load func(context.Context) (*local.GitCredential, time.Duration, error)) *luaCredentialCache {
	life, cancel := context.WithCancel(context.Background())
	return &luaCredentialCache{
		life:   life,
		cancel: cancel,
		done:   make(chan struct{}),
		load:   load,
	}
}

func (cache *luaCredentialCache) Get(ctx context.Context) (*local.GitCredential, error) {
	cache.mu.Lock()
	if err := ctx.Err(); err != nil {
		cache.mu.Unlock()
		return nil, err
	}
	if cache.closed {
		cache.mu.Unlock()
		return nil, errors.New("hosting connection is closed")
	}
	if cache.cached {
		cred := cloneGitCredential(cache.cred)
		cache.mu.Unlock()
		return cred, nil
	}
	running := cache.inFlight
	if running == nil {
		running = &luaCredentialLoad{done: make(chan struct{})}
		cache.inFlight = running
		loadFn := cache.load
		life := cache.life
		cache.jobs.Add(1)
		go func() {
			defer cache.jobs.Done()
			loadCtx, cancel := context.WithTimeout(life, 30*time.Second)
			defer cancel()
			cred, ttl, err := safeCredentialLoad(loadCtx, loadFn)
			cache.mu.Lock()
			if cache.inFlight == running {
				cache.inFlight = nil
			}
			if !cache.closed && err == nil {
				if cache.timer != nil {
					cache.timer.Stop()
					cache.timer = nil
				}
				cache.gen++
				if ttl > 0 {
					gen := cache.gen
					cache.cached = true
					cache.cred = cloneGitCredential(cred)
					cache.timer = time.AfterFunc(ttl, func() {
						cache.mu.Lock()
						if cache.gen == gen {
							cache.cached = false
							cache.cred = nil
							cache.timer = nil
						}
						cache.mu.Unlock()
					})
				} else {
					cache.cached = false
					cache.cred = nil
				}
			}
			running.cred = cloneGitCredential(cred)
			running.err = err
			close(running.done)
			cache.mu.Unlock()
		}()
	}
	cache.mu.Unlock()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-running.done:
		if running.err != nil {
			return nil, running.err
		}
		return cloneGitCredential(running.cred), nil
	}
}

func (cache *luaCredentialCache) Redactions() []string {
	if cache == nil {
		return nil
	}
	cache.mu.Lock()
	cred := cloneGitCredential(cache.cred)
	cache.mu.Unlock()
	if cred == nil {
		return nil
	}
	var private []string
	add := func(value string) {
		if value != "" {
			private = append(private, value)
		}
	}
	add(cred.Token)
	if cred.User != "" || cred.Token != "" {
		add(base64.StdEncoding.EncodeToString([]byte(cred.User + ":" + cred.Token)))
	}
	add(cred.Bearer)
	for _, key := range slices.Sorted(maps.Keys(cred.Headers)) {
		value := cred.Headers[key]
		if value == "" {
			continue
		}
		add(value)
		if scheme, rest, ok := strings.Cut(strings.TrimSpace(value), " "); ok &&
			(strings.EqualFold(scheme, "bearer") || strings.EqualFold(scheme, "basic") || strings.EqualFold(scheme, "token")) {
			add(strings.TrimSpace(rest))
		}
	}
	for _, value := range cred.Redact {
		add(value)
	}
	return private
}

func (cache *luaCredentialCache) Close() error {
	if cache == nil {
		return nil
	}
	cache.mu.Lock()
	if cache.closed {
		cache.mu.Unlock()
		<-cache.done
		return nil
	}
	cache.closed = true
	cache.gen++
	if cache.timer != nil {
		cache.timer.Stop()
		cache.timer = nil
	}
	cache.cached = false
	cache.cred = nil
	cache.cancel()
	cache.mu.Unlock()

	cache.jobs.Wait()

	cache.mu.Lock()
	cache.load = nil
	cache.mu.Unlock()
	close(cache.done)
	return nil
}

type luaHostingInstanceSummary struct {
	Instance string `json:"instance"`
	WebURL   string `json:"webUrl"`
	Path     string `json:"path"`
	Remote   string `json:"remote"`
}

type luaHostingCredentialSnapshot struct {
	Instance string         `json:"instance"`
	WebURL   string         `json:"webUrl"`
	Path     string         `json:"path"`
	Remote   string         `json:"remote"`
	Settings map[string]any `json:"settings"`
}

type luaHostingLease struct {
	id       string
	instance string
	webURL   string
	path     string
	remote   string
	settings map[string]any
}

type luaHostingInstances struct {
	mu      sync.RWMutex
	closed  bool
	next    atomic.Uint64
	order   []string
	byID    map[string]*luaHostingLease
	perInst map[string]int
}

func newLuaHostingInstances() *luaHostingInstances {
	return &luaHostingInstances{
		byID:    map[string]*luaHostingLease{},
		perInst: map[string]int{},
	}
}

func (instances *luaHostingInstances) Register(resolved luaHostingResolved, settings map[string]any) (func(), error) {
	id := strconv.FormatUint(instances.next.Add(1), 10)
	lease := &luaHostingLease{
		id:       id,
		instance: resolved.Instance,
		webURL:   resolved.WebURL,
		path:     resolved.Path,
		remote:   resolved.Remote,
		settings: cloneSettingsMap(settings),
	}
	instances.mu.Lock()
	if instances.closed {
		instances.mu.Unlock()
		return nil, errors.New("hosting link registry is closed")
	}
	if _, exists := instances.perInst[lease.instance]; !exists && len(instances.perInst) >= maxLuaInstances {
		instances.mu.Unlock()
		return nil, errors.New("too many hosting instances")
	}
	if len(instances.byID) >= maxLuaInstanceLeases {
		instances.mu.Unlock()
		return nil, errors.New("too many hosting connections")
	}
	instances.byID[id] = lease
	instances.order = append(instances.order, id)
	instances.perInst[lease.instance]++
	instances.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			instances.mu.Lock()
			defer instances.mu.Unlock()
			existing, ok := instances.byID[id]
			if !ok {
				return
			}
			delete(instances.byID, id)
			instances.perInst[existing.instance]--
			if instances.perInst[existing.instance] <= 0 {
				delete(instances.perInst, existing.instance)
			}
			for i, item := range instances.order {
				if item == id {
					instances.order = slices.Delete(instances.order, i, i+1)
					break
				}
			}
		})
	}, nil
}

func (instances *luaHostingInstances) PublicSnapshots() []luaHostingInstanceSummary {
	instances.mu.RLock()
	defer instances.mu.RUnlock()
	if instances.closed || len(instances.order) == 0 {
		return []luaHostingInstanceSummary{}
	}
	seen := make(map[string]bool, len(instances.order))
	out := make([]luaHostingInstanceSummary, 0, len(instances.order))
	for _, id := range instances.order {
		lease := instances.byID[id]
		if lease == nil {
			continue
		}
		key := lease.instance + "\x00" + lease.webURL
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, luaHostingInstanceSummary{
			Instance: lease.instance,
			WebURL:   lease.webURL,
			Path:     lease.path,
			Remote:   lease.remote,
		})
	}
	return out
}

func urlMatchesPrefix(target *url.URL, prefixRaw string) (int, bool) {
	prefix, err := url.Parse(prefixRaw)
	if err != nil || httpOrigin(prefix) == "" {
		return 0, false
	}
	if httpOrigin(target) != httpOrigin(prefix) {
		return 0, false
	}
	prefixPath := strings.TrimRight(prefix.Path, "/")
	targetPath := target.Path
	if prefixPath == "" {
		return len(prefixRaw), true
	}
	if targetPath == prefixPath || strings.HasPrefix(targetPath, prefixPath+"/") {
		return len(prefixRaw), true
	}
	return 0, false
}

func (instances *luaHostingInstances) CredentialsFor(address *url.URL) []luaHostingCredentialSnapshot {
	instances.mu.RLock()
	defer instances.mu.RUnlock()
	if instances.closed || len(instances.order) == 0 {
		return []luaHostingCredentialSnapshot{}
	}
	bestLen := -1
	type candidate struct {
		lease      *luaHostingLease
		instLen    int
		exactRepo  bool
		orderIndex int
	}
	var matched []candidate
	for idx, id := range instances.order {
		lease := instances.byID[id]
		if lease == nil {
			continue
		}
		instLen, ok := urlMatchesPrefix(address, lease.instance)
		if !ok {
			continue
		}
		if instLen > bestLen {
			bestLen = instLen
		}
		_, exactRepo := urlMatchesPrefix(address, lease.webURL)
		matched = append(matched, candidate{
			lease:      lease,
			instLen:    instLen,
			exactRepo:  exactRepo,
			orderIndex: idx,
		})
	}
	if len(matched) == 0 {
		return []luaHostingCredentialSnapshot{}
	}
	out := make([]luaHostingCredentialSnapshot, 0, len(matched))
	for _, wantExact := range []bool{true, false} {
		for _, item := range matched {
			if item.instLen != bestLen || item.exactRepo != wantExact {
				continue
			}
			out = append(out, luaHostingCredentialSnapshot{
				Instance: item.lease.instance,
				WebURL:   item.lease.webURL,
				Path:     item.lease.path,
				Remote:   item.lease.remote,
				Settings: cloneSettingsMap(item.lease.settings),
			})
		}
	}
	return out
}

func (instances *luaHostingInstances) Close() error {
	if instances == nil {
		return nil
	}
	instances.mu.Lock()
	instances.closed = true
	clear(instances.byID)
	clear(instances.perInst)
	instances.order = nil
	instances.mu.Unlock()
	return nil
}

func decodeLuaLinkMatch(raw json.RawMessage, defaultKind string) *sdk.LinkMatch {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '"' {
		var label string
		if err := json.Unmarshal(trimmed, &label); err != nil || label == "" || len(label) > 1024 {
			return nil
		}
		return &sdk.LinkMatch{Kind: defaultKind, Label: label}
	}
	if trimmed[0] == '{' {
		var match sdk.LinkMatch
		if err := json.Unmarshal(trimmed, &match); err != nil || match.Label == "" || len(match.Label) > 1024 {
			return nil
		}
		if match.Kind == "" {
			match.Kind = defaultKind
		}
		if len(match.Kind) > 64 || len(match.Reference) > 256 {
			return nil
		}
		if match.RepositoryURL != "" {
			if _, normalized, ok := validHostingURL(match.RepositoryURL); ok {
				match.RepositoryURL = strings.TrimRight(normalized, "/")
			} else {
				match.RepositoryURL = ""
			}
		}
		return &match
	}
	return nil
}

func decodeLuaLinkPreview(raw json.RawMessage, defaultKind, fallbackURL string) (*sdk.LinkPreview, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var preview sdk.LinkPreview
	if err := json.Unmarshal(trimmed, &preview); err != nil {
		return nil, errors.New("invalid Lua link preview")
	}
	if preview.Kind == "" {
		preview.Kind = defaultKind
	}
	if preview.URL == "" {
		preview.URL = fallbackURL
	} else if _, normalized, ok := validHostingURL(preview.URL); ok {
		preview.URL = normalized
	} else {
		return nil, errors.New("Lua link preview returned an invalid URL")
	}
	return &preview, nil
}

func validateLuaPullRequestInfo(pr sdk.PullRequestInfo) (sdk.PullRequestInfo, error) {
	if pr.Number <= 0 {
		return sdk.PullRequestInfo{}, errors.New("hosting plugin returned an invalid pull request number")
	}
	switch pr.State {
	case "open", "merged", "closed":
	default:
		return sdk.PullRequestInfo{}, errors.New("hosting plugin returned an invalid pull request state")
	}
	if _, normalized, ok := validHostingURL(pr.URL); ok {
		pr.URL = normalized
	} else {
		return sdk.PullRequestInfo{}, errors.New("hosting plugin returned an invalid pull request URL")
	}
	return pr, nil
}

func validateLuaMergeOutcome(outcome sdk.PullRequestMergeOutcome) (sdk.PullRequestMergeOutcome, error) {
	switch outcome.Kind {
	case "merged", "moved", "conflict", "refused":
		return outcome, nil
	default:
		return sdk.PullRequestMergeOutcome{}, errors.New("hosting plugin returned an invalid merge outcome")
	}
}

func normalizeLuaIssueSummary(issue sdk.IssueSummary) sdk.IssueSummary {
	if issue.Labels == nil {
		issue.Labels = []string{}
	}
	return issue
}

func normalizeLuaIssueDetail(detail sdk.IssueDetail) sdk.IssueDetail {
	detail.IssueSummary = normalizeLuaIssueSummary(detail.IssueSummary)
	if detail.Recent == nil {
		detail.Recent = []sdk.IssueComment{}
	}
	return detail
}

func (program *luaProgram) hosting(pc sdk.PluginContext, provider luaProvider) (sdk.ContextProvider, *sdk.LinkProvider, error) {
	provides := []string{"workspace", "repo"}
	hasTracker := provider.methods["issues"] || provider.methods["issue"]
	if hasTracker {
		provides = append(provides, "tracker")
	}

	var instances *luaHostingInstances
	if provider.methods["matchLink"] {
		instances = newLuaHostingInstances()
		if err := pc.OnDispose(func(context.Context) error { return instances.Close() }); err != nil {
			_ = instances.Close()
			return sdk.ContextProvider{}, nil, err
		}
	}

	schema := provider.settings
	defaultDataDir := filepath.Join(program.dataDir, provider.kind)
	ctxProvider := sdk.ContextProvider{
		NeedsPluginSettings: provider.needsPluginSettings,
		PluginFields:        slices.Clone(provider.pluginFields),
		Browse:              local.BrowseHostedDirectory,
		NewSourceDefaults:   func() map[string]any { return local.HostedSourceDefaults(program.settings) },
		Info: sdk.ContextProviderInfo{
			Kind:     provider.kind,
			Title:    provider.title,
			Hosting:  true,
			Provides: provides,
			Settings: schema,
		},
		ValidateSettings: func(values, previous map[string]any) error {
			cleanValues := cleanLuaSettings(values)
			if provider.hasNetworkOrigin {
				if err := validateNetworkOriginSettings(schema, cleanValues); err != nil {
					return err
				}
			}
			if provider.methods["validateSettings"] {
				var raw json.RawMessage
				var err error
				if previous == nil {
					err = program.result(context.Background(), provider, "validateSettings", cleanValues, &raw, cleanValues)
				} else {
					err = program.result(context.Background(), provider, "validateSettings", cleanValues, &raw, cleanValues, cleanLuaSettings(previous))
				}
				if err != nil {
					var known *domainerr.Error
					if errors.As(err, &known) {
						return err
					}
					return domainerr.New("error.invalidBody", map[string]any{"reason": err.Error()})
				}
				if err := decodeLuaValidationResult(raw); err != nil {
					return err
				}
			}
			if previous == nil {
				return nil
			}
			prevResolved, err := program.resolveHosting(provider, previous)
			if err != nil {
				return err
			}
			return local.CheckHostedDirectoryChange(defaultDataDir, prevResolved.Path, prevResolved.Namespace, cleanValues[local.HostedDirectory], previous[local.HostedDirectory])
		},
		SecretsFor: func(values map[string]any) (string, error) {
			resolved, err := program.resolveHosting(provider, values)
			if err != nil {
				return "", err
			}
			return resolved.Instance, nil
		},
		Connect: func(ctx context.Context, rawValues map[string]any) (sdk.Capabilities, error) {
			values := cloneSettingsMap(rawValues)
			resolved, err := program.resolveHosting(provider, values)
			if err != nil {
				return sdk.Capabilities{}, err
			}
			resolvedMap := resolved.toMap()
			dataDir, err := local.HostedDataDir(defaultDataDir, values[local.HostedDirectory])
			if err != nil {
				return sdk.Capabilities{}, err
			}

			var creds *luaCredentialCache
			callHosting := func(ctx context.Context, method string, out any, args ...any) error {
				private := program.secretValues(&provider, values)
				private = append(private, creds.Redactions()...)
				return program.invoke(ctx, 30*time.Second, true, private, func(definition *lua.LTable) (*lua.LFunction, error) {
					return lookupProviderMethod(definition, provider, method)
				}, func(lv luaValues, fn *lua.LFunction) error {
					input, err := luaArgs(lv, args)
					if err != nil {
						return err
					}
					state := lv.state
					if err := state.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, input...); err != nil {
						return err
					}
					ret := state.Get(-1)
					state.Pop(1)
					return lv.decode(ret, out)
				})
			}

			metadata := hostinghttp.NewMemo(5*time.Minute, func(ctx context.Context) (luaHostingRepoMeta, error) {
				var meta luaHostingRepoMeta
				if err := callHosting(ctx, "repository", &meta, values, resolvedMap); err != nil {
					return luaHostingRepoMeta{}, err
				}
				meta.DefaultBranch = textutil.Trim(meta.DefaultBranch)
				if meta.DefaultBranch == "" || len(meta.DefaultBranch) > 256 || strings.ContainsAny(meta.DefaultBranch, "\r\n\x00") {
					return luaHostingRepoMeta{}, errors.New("hosting repository callback must return a valid defaultBranch")
				}
				return meta, nil
			}, nil)

			var credFn func(context.Context) (*local.GitCredential, error)
			if provider.methods["gitAuth"] {
				creds = newLuaCredentialCache(func(ctx context.Context) (*local.GitCredential, time.Duration, error) {
					var raw *luaGitAuth
					if err := callHosting(ctx, "gitAuth", &raw, values, resolvedMap); err != nil {
						return nil, 0, err
					}
					if raw == nil {
						return nil, defaultLuaGitAuthTTL, nil
					}
					cred := &local.GitCredential{
						User:    raw.User,
						Token:   raw.Token,
						Bearer:  raw.Bearer,
						Headers: maps.Clone(raw.Headers),
						Redact:  slices.Clone(raw.Redact),
					}
					if _, err := local.HostedGitEnv(resolved.RemoteURL, cred); err != nil {
						return nil, 0, err
					}
					ttl := defaultLuaGitAuthTTL
					if raw.TTLSec != nil {
						sec := *raw.TTLSec
						if sec <= 0 {
							ttl = 0
						} else {
							ttl = min(time.Duration(sec)*time.Second, maxLuaGitAuthTTL)
						}
					}
					return cred, ttl, nil
				})
				credFn = creds.Get
			}

			defaultBranch := func(ctx context.Context) (string, error) {
				meta, err := metadata.Get(ctx)
				return meta.DefaultBranch, err
			}
			isPublic := func(ctx context.Context) (bool, error) {
				meta, err := metadata.Get(ctx)
				return meta.IsPublic, err
			}

			clone, err := local.NewHosted(local.HostedOptions{
				DataDir:       dataDir,
				Path:          resolved.Path,
				RemoteURL:     resolved.RemoteURL,
				Namespace:     resolved.Namespace,
				Credential:    credFn,
				DefaultBranch: defaultBranch,
			})
			if err != nil {
				_ = metadata.Close()
				_ = creds.Close()
				return sdk.Capabilities{}, err
			}

			if _, err := metadata.Get(ctx); err != nil {
				_ = clone.Close()
				_ = metadata.Close()
				_ = creds.Close()
				return sdk.Capabilities{}, err
			}

			var releaseLease func()
			if instances != nil {
				release, err := instances.Register(resolved, values)
				if err != nil {
					_ = clone.Close()
					_ = metadata.Close()
					_ = creds.Close()
					return sdk.Capabilities{}, err
				}
				releaseLease = release
			}

			redactWithCreds := func(text string) string {
				private := program.secretValues(&provider, values)
				private = append(private, creds.Redactions()...)
				if len(private) == 0 {
					return text
				}
				return secrets.Redact(text, private)
			}

			repo := &sdk.RepoCapability{
				Remote:        resolved.Remote,
				WebURL:        resolved.WebURL,
				DefaultBranch: defaultBranch,
				IsPublic:      isPublic,
				Fetch:         clone.Fetch,
				Push:          clone.Push,
				Objects:       clone.Objects(),
				Checks: func(ctx context.Context, sha string) ([]sdk.CheckInfo, error) {
					return []sdk.CheckInfo{}, nil
				},
			}
			if provider.methods["pullRequestFor"] {
				repo.PullRequestFor = func(ctx context.Context, branch string) (*sdk.PullRequestInfo, error) {
					var pr *sdk.PullRequestInfo
					if err := callHosting(ctx, "pullRequestFor", &pr, values, resolvedMap, branch); err != nil {
						return nil, err
					}
					if pr == nil {
						return nil, nil
					}
					checked, err := validateLuaPullRequestInfo(*pr)
					if err != nil {
						return nil, err
					}
					return &checked, nil
				}
			}
			if provider.methods["pullRequest"] {
				repo.PullRequest = func(ctx context.Context, number int) (sdk.PullRequestInfo, error) {
					var pr sdk.PullRequestInfo
					if err := callHosting(ctx, "pullRequest", &pr, values, resolvedMap, number); err != nil {
						return sdk.PullRequestInfo{}, err
					}
					return validateLuaPullRequestInfo(pr)
				}
			}
			if provider.methods["openPullRequest"] {
				repo.OpenPullRequest = func(ctx context.Context, input sdk.OpenPullRequest) (sdk.PullRequestInfo, error) {
					if input.Base == nil || textutil.Trim(*input.Base) == "" {
						base, err := defaultBranch(ctx)
						if err != nil {
							return sdk.PullRequestInfo{}, err
						}
						input.Base = &base
					}
					var pr sdk.PullRequestInfo
					if err := callHosting(ctx, "openPullRequest", &pr, values, resolvedMap, input); err != nil {
						return sdk.PullRequestInfo{}, err
					}
					return validateLuaPullRequestInfo(pr)
				}
			}
			if provider.methods["mergePullRequest"] {
				repo.MergePullRequest = func(ctx context.Context, number int, method, headSHA string) (sdk.PullRequestMergeOutcome, error) {
					var outcome sdk.PullRequestMergeOutcome
					if err := callHosting(ctx, "mergePullRequest", &outcome, values, resolvedMap, number, method, headSHA); err != nil {
						return sdk.PullRequestMergeOutcome{}, err
					}
					return validateLuaMergeOutcome(outcome)
				}
			}
			if provider.methods["checks"] {
				repo.Checks = func(ctx context.Context, sha string) ([]sdk.CheckInfo, error) {
					var checks []sdk.CheckInfo
					if err := callHosting(ctx, "checks", &checks, values, resolvedMap, sha); err != nil {
						return nil, err
					}
					if checks == nil {
						return []sdk.CheckInfo{}, nil
					}
					if len(checks) > maxLuaHostingChecks {
						checks = slices.Clone(checks[:maxLuaHostingChecks])
					}
					return checks, nil
				}
			}
			if provider.methods["checkLog"] {
				repo.CheckLog = func(ctx context.Context, id string) (string, error) {
					var logText string
					if err := callHosting(ctx, "checkLog", &logText, values, resolvedMap, id); err != nil {
						return "", err
					}
					if header, body, ok := strings.Cut(logText, "\n"); ok &&
						strings.HasPrefix(header, "[… ") && strings.HasSuffix(header, " characters cut …]") &&
						len(utf16.Encode([]rune(body))) <= maxLuaCheckLogUnits {
						return redactWithCreds(logText), nil
					}
					tailed, err := hostinghttp.Tail(strings.NewReader(logText), maxLuaCheckLogUnits)
					if err != nil {
						return "", err
					}
					return redactWithCreds(tailed), nil
				}
			}

			var tracker *sdk.TrackerCapability
			if hasTracker {
				tracker = &sdk.TrackerCapability{
					Name:   resolved.Remote,
					WebURL: resolved.IssuesWebURL,
				}
				if provider.methods["issues"] {
					tracker.List = func(ctx context.Context, query sdk.IssueQuery) ([]sdk.IssueSummary, error) {
						var items []sdk.IssueSummary
						if err := callHosting(ctx, "issues", &items, values, resolvedMap, query); err != nil {
							return nil, err
						}
						if items == nil {
							return []sdk.IssueSummary{}, nil
						}
						for i := range items {
							items[i] = normalizeLuaIssueSummary(items[i])
						}
						return items, nil
					}
				}
				if provider.methods["issue"] {
					tracker.Issue = func(ctx context.Context, number int) (sdk.IssueDetail, error) {
						var detail sdk.IssueDetail
						if err := callHosting(ctx, "issue", &detail, values, resolvedMap, number); err != nil {
							return sdk.IssueDetail{}, err
						}
						return normalizeLuaIssueDetail(detail), nil
					}
				}
				if provider.methods["commentIssue"] {
					tracker.Comment = func(ctx context.Context, number int, body string) (sdk.IssueComment, error) {
						var comment sdk.IssueComment
						if err := callHosting(ctx, "commentIssue", &comment, values, resolvedMap, number, body); err != nil {
							return sdk.IssueComment{}, err
						}
						return comment, nil
					}
				}
				if provider.methods["setIssueState"] {
					tracker.SetState = func(ctx context.Context, number int, state, reason string) (sdk.IssueSummary, error) {
						var summary sdk.IssueSummary
						if err := callHosting(ctx, "setIssueState", &summary, values, resolvedMap, number, state, reason); err != nil {
							return sdk.IssueSummary{}, err
						}
						return normalizeLuaIssueSummary(summary), nil
					}
				}
			}

			var once sync.Once
			var closeErr error
			closeFn := func() error {
				once.Do(func() {
					if releaseLease != nil {
						releaseLease()
					}
					closeErr = errors.Join(clone.Close(), metadata.Close(), creds.Close())
				})
				return closeErr
			}
			return sdk.Capabilities{
				Workspace: clone.Capability(),
				Repo:      repo,
				Tracker:   tracker,
				Close:     closeFn,
			}, nil
		},
	}

	var linkProvider *sdk.LinkProvider
	if instances != nil {
		title := provider.linkTitle
		if len(title) == 0 {
			title = sdk.LocalizedText{"zh-CN": provider.title["zh-CN"] + " 链接"}
			if en := textutil.Trim(provider.title["en"]); en != "" {
				title["en"] = en + " links"
			}
		}
		life, cancel := context.WithCancel(context.Background())
		var mu sync.Mutex
		var jobs sync.WaitGroup
		closed := false
		active := 0
		done := make(chan struct{})
		linkProvider = &sdk.LinkProvider{
			Kind:  provider.kind,
			Title: title,
			Match: func(address *url.URL) *sdk.LinkMatch {
				var raw json.RawMessage
				if err := program.result(context.Background(), provider, "matchLink", nil, &raw, address.String(), instances.PublicSnapshots()); err != nil {
					return nil
				}
				return decodeLuaLinkMatch(raw, provider.kind)
			},
			Preview: func(ctx context.Context, address *url.URL) (*sdk.LinkPreview, error) {
				mu.Lock()
				if closed {
					mu.Unlock()
					return nil, errors.New("hosting link provider is closed")
				}
				if active >= maxLuaLinkConcurrent {
					mu.Unlock()
					return nil, errors.New("hosting link preview queue is full")
				}
				active++
				jobs.Add(1)
				mu.Unlock()
				defer func() {
					mu.Lock()
					active--
					mu.Unlock()
					jobs.Done()
				}()

				callCtx, stopTimeout := context.WithTimeout(ctx, 10*time.Second)
				stopLife := context.AfterFunc(life, stopTimeout)
				defer stopLife()
				defer stopTimeout()

				creds := instances.CredentialsFor(address)
				previewCtx := map[string]any{
					"instances":   instances.PublicSnapshots(),
					"credentials": creds,
				}
				var private []string
				for _, snap := range creds {
					private = append(private, collectSchemaSecrets(&schema, snap.Settings)...)
				}
				var raw json.RawMessage
				err := program.invoke(callCtx, 10*time.Second, true, append(program.secretValues(&provider, nil), private...), func(definition *lua.LTable) (*lua.LFunction, error) {
					return lookupProviderMethod(definition, provider, "previewLink")
				}, func(values luaValues, fn *lua.LFunction) error {
					input, err := luaArgs(values, []any{address.String(), previewCtx})
					if err != nil {
						return err
					}
					state := values.state
					if err := state.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, input...); err != nil {
						return err
					}
					ret := state.Get(-1)
					state.Pop(1)
					return values.decode(ret, &raw)
				})
				if err != nil {
					return nil, err
				}
				return decodeLuaLinkPreview(raw, provider.kind, address.String())
			},
			Close: func() error {
				mu.Lock()
				if closed {
					mu.Unlock()
					<-done
					return nil
				}
				closed = true
				cancel()
				mu.Unlock()
				jobs.Wait()
				_ = instances.Close()
				close(done)
				return nil
			},
		}
	}

	return ctxProvider, linkProvider, nil
}
