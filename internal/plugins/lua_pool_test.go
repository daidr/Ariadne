package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daidr/Ariadne/sdk"
	lua "github.com/yuin/gopher-lua"
)

func compileTestLuaProgram(t *testing.T, source string, settingsFn func() map[string]any) (*luaProgram, []luaProvider, context.CancelFunc) {
	t.Helper()
	if _, err := compilePlugin(t.Context(), "pool_test.lua", []byte(source)); err != nil {
		t.Fatalf("compilePlugin failed: %v", err)
	}
	life, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)

	bundle, err := buildWhiteBoxProgram(t.Context(), source, life, settingsFn)
	if err != nil {
		t.Fatalf("buildWhiteBoxProgram failed: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = bundle.program.close(context.Background())
	})
	return bundle.program, bundle.providers, cancel
}

type testLuaBundle struct {
	program   *luaProgram
	providers []luaProvider
}

func buildWhiteBoxProgram(ctx context.Context, source string, life context.Context, settingsFn func() map[string]any) (testLuaBundle, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	values := newLuaState(ctx, nil)
	defer values.state.Close()
	fn, err := values.state.LoadString(source)
	if err != nil {
		return testLuaBundle{}, err
	}
	proto := fn.Proto
	definition, err := luaDefinition(values, proto)
	if err != nil {
		return testLuaBundle{}, err
	}
	providers, err := luaProviders(values, definition)
	if err != nil {
		return testLuaBundle{}, err
	}
	origins := map[string]bool{}
	if raw := definition.RawGetString("network"); raw != lua.LNil {
		var list []string
		if err := values.decode(raw, &list); err != nil {
			return testLuaBundle{}, err
		}
		for _, item := range list {
			if origin, ok := parseNetworkOrigin(item); ok {
				origins[origin] = true
			}
		}
	}
	var schema *sdk.SettingsSchema
	if raw := definition.RawGetString("settings"); raw != lua.LNil {
		if err := values.decode(raw, &schema); err != nil {
			return testLuaBundle{}, err
		}
	}
	program := &luaProgram{
		pluginID:       "pool-test",
		proto:          proto,
		life:           life,
		client:         newPluginHTTP(),
		origins:        origins,
		slots:          make(chan struct{}, luaPoolSize),
		maxPool:        luaPoolSize,
		settingsSchema: schema,
		settings:       settingsFn,
	}
	return testLuaBundle{program: program, providers: providers}, nil
}

func TestLuaVMPoolReuseConcurrencyAndUnloadCleanup(t *testing.T) {
	const workers = 6
	release := make(chan struct{})
	var arrivedMu sync.Mutex
	arrived := 0
	allArrived := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/barrier":
			arrivedMu.Lock()
			arrived++
			if arrived == workers {
				close(allArrived)
			}
			arrivedMu.Unlock()
			select {
			case <-release:
			case <-r.Context().Done():
			}
			_, _ = io.WriteString(w, "ok")
		case "/hold":
			<-r.Context().Done()
		default:
			_, _ = io.WriteString(w, "ok")
		}
	}))
	defer server.Close()

	script := fmt.Sprintf(`
local calls = 0
local title = { ["zh-CN"] = "池化测试", en = "Pool Test" }
return {
	version = 1,
	id = "pool-reuse",
	name = title,
	network = { %q },
	searches = {{
		kind = "pool-search",
		title = title,
		search = function(query, limit)
			calls = calls + 1
			assert(calls == 1, "chunk local leaked across calls")
			if query == "barrier" then
				local res = ariadne.http({ url = %q .. "/barrier" })
				assert(res.status == 200)
			elseif query == "hold" then
				ariadne.http({ url = %q .. "/hold" })
			end
			return {{ title = query, url = %q, snippet = "ok" }}
		end,
	}},
}
`, server.URL, server.URL, server.URL, server.URL)

	program, providers, cancelLife := compileTestLuaProgram(t, script, nil)
	provider := providers[0]

	// 1. Sequential calls reuse a single pooled VM.
	for i := range 8 {
		var out json.RawMessage
		if err := program.result(t.Context(), provider, "search", nil, &out, fmt.Sprintf("seq-%d", i), 5); err != nil {
			t.Fatalf("sequential call %d failed: %v", i, err)
		}
	}
	program.mu.Lock()
	if program.createdVMs != 1 || program.reusedVMs != 7 || program.discardedVMs != 0 || len(program.pool) != 1 {
		t.Fatalf("unexpected sequential pool stats: created=%d reused=%d discarded=%d idle=%d",
			program.createdVMs, program.reusedVMs, program.discardedVMs, len(program.pool))
	}
	program.mu.Unlock()

	// 2. Concurrent calls expand the pool up to concurrency and return all VMs cleanly.
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			var out json.RawMessage
			errs <- program.result(t.Context(), provider, "search", nil, &out, "barrier", idx+1)
		}(i)
	}
	select {
	case <-allArrived:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("concurrent calls did not reach barrier")
	}
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent call failed: %v", err)
		}
	}

	program.mu.Lock()
	if program.createdVMs != workers || len(program.pool) != workers || program.discardedVMs != 0 {
		t.Fatalf("unexpected concurrent pool stats: created=%d reused=%d discarded=%d idle=%d",
			program.createdVMs, program.reusedVMs, program.discardedVMs, len(program.pool))
	}
	idleStates := make([]*lua.LState, 0, len(program.pool))
	for _, vm := range program.pool {
		idleStates = append(idleStates, vm.values.state)
	}
	program.mu.Unlock()

	// 3. Start one in-flight call, then cancel lifetime and close program.
	inFlightDone := make(chan error, 1)
	go func() {
		var out json.RawMessage
		inFlightDone <- program.result(t.Context(), provider, "search", nil, &out, "hold", 1)
	}()
	// Wait briefly until one VM is popped from the pool.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		program.mu.Lock()
		idleNow := len(program.pool)
		program.mu.Unlock()
		if idleNow < workers {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancelLife()
	if err := program.close(t.Context()); err != nil {
		t.Fatalf("program.close failed: %v", err)
	}
	select {
	case err := <-inFlightDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected in-flight call to cancel on close, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight call did not exit after close")
	}

	program.mu.Lock()
	remaining := len(program.pool)
	program.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected empty pool after close, got %d", remaining)
	}
	for i, st := range idleStates {
		if !st.IsClosed() {
			t.Fatalf("pooled LState[%d] was not closed on program.close", i)
		}
	}
}

func TestLuaVMPoolStateIsolationAndDirtyDisposal(t *testing.T) {
	script := `
local title = { ["zh-CN"] = "隔离测试", en = "Isolation Test" }
return {
	version = 1,
	id = "pool-isolation",
	name = title,
	searches = {{
		kind = "iso-search",
		title = title,
		search = function(mode)
			if mode == "probe" then
				assert(leaked_global == nil, "leaked global persisted")
				assert(tostring(42) == "42", "base tostring corrupted")
				assert(string.evil == nil, "string table polluted")
				assert(getmetatable("").evil == nil, "string metatable polluted")
				assert(("").leaked == nil, "spoofed string metatable leaked")
				assert(("abc"):upper() == "ABC", "string metatable method broken")
				assert(table.evil == nil, "table module polluted")
				assert(math.evil == nil, "math module polluted")
				assert(ariadne.evil == nil, "ariadne table polluted")
				assert(getmetatable(_G) == nil, "_G metatable polluted")
				assert(getmetatable(1) == nil, "number metatable polluted")
				assert(getmetatable(ariadne.null) == nil, "null userdata metatable polluted")
				assert(ariadne.settings().flag == "ok", "settings unavailable")
				return {{ title = "clean", url = "https://example.test", snippet = "ok" }}
			elseif mode == "accidental-global" then
				leaked_global = "secret"
				tostring = nil
				return {{ title = "mutated-g", url = "https://example.test", snippet = "ok" }}
			elseif mode == "dirty-string" then
				string.evil = "x"
			elseif mode == "dirty-string-mt" then
				getmetatable("").evil = "x"
			elseif mode == "dirty-string-mt-spoof" then
				setmetatable("", { __metatable = string, __index = { leaked = "secret" } })
			elseif mode == "dirty-table" then
				table.evil = "x"
			elseif mode == "dirty-math" then
				math.evil = "x"
			elseif mode == "dirty-ariadne" then
				ariadne.evil = "x"
			elseif mode == "dirty-g-mt" then
				setmetatable(_G, { evil = true })
			elseif mode == "dirty-g-table-key" then
				_G[{}] = 1
			elseif mode == "dirty-g-zero-key" then
				_G[0] = 1
			elseif mode == "dirty-g-sparse-array-key" then
				_G[2] = 1
			elseif mode == "dirty-number-mt" then
				setmetatable(1, { evil = true })
			elseif mode == "dirty-null-mt" then
				setmetatable(ariadne.null, { evil = true })
			elseif mode == "dirty-fenv" then
				setfenv(0, { _G = _G })
			elseif mode == "dirty-settings" then
				ariadne.settings = function() return { flag = "spoofed" } end
			elseif string.sub(mode, 1, 4) == "dyn:" then
				_G[mode] = "dynamic"
			elseif mode == "lua-error" then
				error("deliberate failure")
			elseif mode == "spin" then
				while true do end
			end
			return {{ title = mode, url = "https://example.test", snippet = "ok" }}
		end,
	}},
}
`
	program, providers, _ := compileTestLuaProgram(t, script, func() map[string]any {
		return map[string]any{"flag": "ok"}
	})
	provider := providers[0]

	callSearch := func(ctx context.Context, mode string) error {
		var out json.RawMessage
		return program.result(ctx, provider, "search", nil, &out, mode, 1)
	}

	// Repeated accidental writes to the same fixed global name & overwritten base functions
	// are cleanly reset while STILL reusing the VM beyond maxResetExtraGlobals calls.
	const repeatCalls = maxResetExtraGlobals + 6
	for range repeatCalls {
		if err := callSearch(t.Context(), "accidental-global"); err != nil {
			t.Fatalf("accidental-global call failed: %v", err)
		}
	}
	if err := callSearch(t.Context(), "probe"); err != nil {
		t.Fatalf("probe after accidental-global failed: %v", err)
	}
	program.mu.Lock()
	if program.createdVMs != 1 || program.reusedVMs != repeatCalls || program.discardedVMs != 0 {
		t.Fatalf("expected fixed-name global reset to keep reusing VM cleanly, got created=%d reused=%d discarded=%d",
			program.createdVMs, program.reusedVMs, program.discardedVMs)
	}
	program.mu.Unlock()

	// Cumulative distinct extra global string keys across calls are bounded by maxResetExtraGlobals
	// so gopher-lua's LTable.keys/k2i cannot grow without bound.
	// Note: accidental-global already used 1 slot ("leaked_global"), so maxResetExtraGlobals-1
	// more distinct keys fit on the same VM, and the next distinct key discards the VM.
	for i := 1; i < maxResetExtraGlobals; i++ {
		if err := callSearch(t.Context(), fmt.Sprintf("dyn:%d", i)); err != nil {
			t.Fatalf("dyn:%d failed: %v", i, err)
		}
	}
	program.mu.Lock()
	if program.createdVMs != 1 || program.discardedVMs != 0 || len(program.pool) != 1 {
		t.Fatalf("expected VM reuse up to cumulative distinct extra global cap, got created=%d discarded=%d idle=%d",
			program.createdVMs, program.discardedVMs, len(program.pool))
	}
	program.mu.Unlock()

	if err := callSearch(t.Context(), fmt.Sprintf("dyn:%d", maxResetExtraGlobals)); err != nil {
		t.Fatalf("overflow dyn global call failed: %v", err)
	}
	program.mu.Lock()
	if program.discardedVMs != 1 || len(program.pool) != 0 {
		t.Fatalf("exceeding cumulative extra global cap did not discard VM: discarded=%d idle=%d",
			program.discardedVMs, len(program.pool))
	}
	program.mu.Unlock()
	if err := callSearch(t.Context(), "probe"); err != nil {
		t.Fatalf("probe after cumulative extra global disposal failed: %v", err)
	}

	// Every dirty mutation mode MUST discard and close the VM, never leaking to the next probe.
	dirtyModes := []string{
		"dirty-string",
		"dirty-string-mt",
		"dirty-string-mt-spoof",
		"dirty-table",
		"dirty-math",
		"dirty-ariadne",
		"dirty-g-mt",
		"dirty-g-table-key",
		"dirty-g-zero-key",
		"dirty-g-sparse-array-key",
		"dirty-number-mt",
		"dirty-null-mt",
		"dirty-fenv",
		"dirty-settings",
	}
	for _, mode := range dirtyModes {
		program.mu.Lock()
		prevDiscarded := program.discardedVMs
		program.mu.Unlock()

		if err := callSearch(t.Context(), mode); err != nil {
			t.Fatalf("%s failed unexpectedly: %v", mode, err)
		}
		program.mu.Lock()
		discardedAfter := program.discardedVMs
		idleAfter := len(program.pool)
		program.mu.Unlock()
		if discardedAfter != prevDiscarded+1 {
			t.Fatalf("%s did not discard dirty VM: before=%d after=%d", mode, prevDiscarded, discardedAfter)
		}
		if idleAfter != 0 {
			t.Fatalf("%s left dirty VM in pool: idle=%d", mode, idleAfter)
		}
		if err := callSearch(t.Context(), "probe"); err != nil {
			t.Fatalf("probe after %s failed: %v", mode, err)
		}
	}

	// Lua runtime error discards the VM.
	program.mu.Lock()
	prevDiscarded := program.discardedVMs
	program.mu.Unlock()
	if err := callSearch(t.Context(), "lua-error"); err == nil || !strings.Contains(err.Error(), "deliberate failure") {
		t.Fatalf("expected deliberate lua error, got %v", err)
	}
	program.mu.Lock()
	if program.discardedVMs != prevDiscarded+1 || len(program.pool) != 0 {
		t.Fatalf("lua-error did not discard VM: discarded=%d idle=%d", program.discardedVMs, len(program.pool))
	}
	program.mu.Unlock()

	// Timeout discards the VM.
	if err := callSearch(t.Context(), "probe"); err != nil {
		t.Fatalf("probe before timeout failed: %v", err)
	}
	program.mu.Lock()
	prevDiscarded = program.discardedVMs
	program.mu.Unlock()
	short, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if err := callSearch(short, "spin"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected timeout on spin, got %v", err)
	}
	program.mu.Lock()
	if program.discardedVMs != prevDiscarded+1 || len(program.pool) != 0 {
		t.Fatalf("timeout did not discard VM: discarded=%d idle=%d", program.discardedVMs, len(program.pool))
	}
	program.mu.Unlock()

	// Go panic inside run callback discards and closes the VM.
	if err := callSearch(t.Context(), "probe"); err != nil {
		t.Fatalf("probe before panic failed: %v", err)
	}
	program.mu.Lock()
	prevDiscarded = program.discardedVMs
	pooledState := program.pool[0].values.state
	program.mu.Unlock()

	panicErr := program.call(t.Context(), provider, "search", time.Second, false, nil, func(luaValues, *lua.LFunction) error {
		panic("boom")
	})
	if panicErr == nil || !strings.Contains(panicErr.Error(), "panic") {
		t.Fatalf("expected panic error, got %v", panicErr)
	}
	if !pooledState.IsClosed() {
		t.Fatal("panicked VM was not closed")
	}
	program.mu.Lock()
	if program.discardedVMs != prevDiscarded+1 || len(program.pool) != 0 {
		t.Fatalf("panic did not discard VM: discarded=%d idle=%d", program.discardedVMs, len(program.pool))
	}
	program.mu.Unlock()
}

func TestLuaVMPoolPerCallIOBoundaryIsolation(t *testing.T) {
	serverA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "from-A")
	}))
	defer serverA.Close()
	serverB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "from-B")
	}))
	defer serverB.Close()

	script := `
local title = { ["zh-CN"] = "调用边界隔离测试", en = "IO Boundary Isolation" }
return {
	version = 1,
	id = "io-boundary-isolation",
	name = title,
	searches = {{
		kind = "io-search",
		title = title,
		search = function(targetUrl, limit)
			local res = ariadne.http({ url = targetUrl })
			return {{ title = res.body, url = targetUrl, snippet = "ok" }}
		end,
	}},
	links = {{
		kind = "io-link",
		title = title,
		match = function(targetUrl)
			local okHTTP = pcall(function() ariadne.http({ url = targetUrl }) end)
			local okEnv = pcall(function() ariadne.env("PATH") end)
			local okExec = pcall(function() ariadne.exec({ "echo", "hi" }) end)
			if okHTTP or okEnv or okExec then
				return "leaked"
			end
			return "blocked"
		end,
		preview = function(url) return { url = url, title = "ok" } end,
	}},
}
`
	program, providers, _ := compileTestLuaProgram(t, script, nil)
	searchProvider := providers[0]
	linkProvider := providers[1]

	// Call 1 runs with I/O enabled and populates the VM pool.
	var out json.RawMessage
	if err := program.result(t.Context(), searchProvider, "search", nil, &out, serverA.URL, 1); err != nil {
		t.Fatalf("call A failed: %v", err)
	}
	// Call 2 reuses the pooled VM inside pure-parsing match(), where HTTP/env/exec MUST be disabled.
	var label string
	if err := program.result(t.Context(), linkProvider, "match", nil, &label, serverA.URL); err != nil {
		t.Fatalf("match call failed: %v", err)
	}
	if label != "blocked" {
		t.Fatalf("reused VM leaked I/O permission into match(): got %q", label)
	}
	// Call 3 reaches a different HTTP host without static network whitelist declaration and reuses the VM.
	if err := program.result(t.Context(), searchProvider, "search", nil, &out, serverB.URL, 1); err != nil {
		t.Fatalf("call B failed: %v", err)
	}
	program.mu.Lock()
	reused := program.reusedVMs
	program.mu.Unlock()
	if reused < 2 {
		t.Fatalf("expected pooled VM reuse across calls, got reused=%d", reused)
	}
}

func TestLuaValuesDirectConversionRoundTrip(t *testing.T) {
	values := newLuaState(t.Context(), nil)
	defer values.state.Close()

	var nilMap map[string]any
	var nilSlice []any
	args, err := luaArgs(values, []any{
		"hello",
		int64(42),
		true,
		nil,
		nilMap,
		nilSlice,
		map[string]any{"emptyMap": map[string]any{}, "emptyArr": []any{}, "tags": []string{"a", "b"}},
		map[string]string{"k": "v"},
	})
	if err != nil {
		t.Fatalf("luaArgs failed: %v", err)
	}
	if len(args) != 8 {
		t.Fatalf("expected 8 args, got %d", len(args))
	}
	if args[0] != lua.LString("hello") || args[1] != lua.LNumber(42) || args[2] != lua.LTrue ||
		args[3] != values.null || args[4] != values.null || args[5] != values.null {
		t.Fatalf("unexpected primitive/nil conversions: %#v", args[:6])
	}

	var decodedMap map[string]any
	if err := values.decode(args[6], &decodedMap); err != nil {
		t.Fatalf("decode map failed: %v", err)
	}
	expectedMap := map[string]any{
		"emptyMap": map[string]any{},
		"emptyArr": []any{},
		"tags":     []any{"a", "b"},
	}
	if !reflect.DeepEqual(decodedMap, expectedMap) {
		t.Fatalf("decodedMap = %#v, want %#v", decodedMap, expectedMap)
	}

	var label *string
	if err := values.decode(lua.LString("Matched"), &label); err != nil || label == nil || *label != "Matched" {
		t.Fatalf("decode *string = %v, err = %v", label, err)
	}
	if err := values.decode(lua.LNil, &label); err != nil || label != nil {
		t.Fatalf("decode nil -> *string = %v, err = %v", label, err)
	}
	if err := values.decode(lua.LNumber(123), &label); err == nil {
		t.Fatal("expected type mismatch error when decoding number into *string")
	}

	var raw json.RawMessage
	if err := values.decode(args[7], &raw); err != nil || string(raw) != `{"k":"v"}` {
		t.Fatalf("decode raw = %q, err = %v", string(raw), err)
	}
}

func BenchmarkLuaPooledLinkMatch(b *testing.B) {
	script := `
local title = { ["zh-CN"] = "链接基准", en = "Link Bench" }
return {
	version = 1,
	id = "link-bench",
	name = title,
	links = {{
		kind = "bench-link",
		title = title,
		match = function(url)
			if string.sub(url, 1, 20) == "https://example.test" then
				return "Example"
			end
			return nil
		end,
		preview = function(url)
			return { url = url, title = "Example" }
		end,
	}},
}
`
	life, cancel := context.WithCancel(context.Background())
	defer cancel()
	bundle, err := buildWhiteBoxProgram(context.Background(), script, life, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		cancel()
		_ = bundle.program.close(context.Background())
	}()
	provider := bundle.providers[0]

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var label *string
		if err := bundle.program.result(context.Background(), provider, "match", nil, &label, "https://example.test/item/42"); err != nil {
			b.Fatal(err)
		}
		if label == nil || *label != "Example" {
			b.Fatalf("unexpected label: %v", label)
		}
	}
}
