package plugins

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/hostinghttp"
	"github.com/daidr/Ariadne/internal/local"
	"github.com/daidr/Ariadne/internal/process"
	"github.com/daidr/Ariadne/internal/secrets"
	"github.com/daidr/Ariadne/internal/textutil"
	"github.com/daidr/Ariadne/sdk"
	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/parse"
)

var luaCalls = make(chan struct{}, 32)
var errLuaBusy = errors.New("Lua plugin has too many active calls")

type luaProvider struct {
	group, kind         string
	index               int
	methods             map[string]bool
	title               sdk.LocalizedText
	linkTitle           sdk.LocalizedText
	localizedDesc       sdk.LocalizedText
	settings            sdk.SettingsSchema
	capabilities        sdk.ModelProviderCapabilities
	hasNetworkOrigin    bool
	usesNetwork         bool
	description         string
	needsPluginSettings bool
	pluginFields        []string
	scope               string
	cacheScope          string
	minIntervalSec      int
	events              []string
}

const (
	luaPoolSize          = 8
	maxResetExtraGlobals = 64
)

type luaVM struct {
	values           luaValues
	http             luaHTTP
	settingsFn       *lua.LFunction
	baseGlobal       map[string]lua.LValue
	baseTable        map[string]lua.LValue
	baseString       map[string]lua.LValue
	baseMath         map[string]lua.LValue
	baseAriadne      map[string]lua.LValue
	seenExtraGlobals map[string]struct{}
	tableMod         *lua.LTable
	stringMod        *lua.LTable
	mathMod          *lua.LTable
	ariadneMod       *lua.LTable
	probeFn          *lua.LFunction
}

type luaProgram struct {
	mu             sync.Mutex
	active         sync.WaitGroup
	pluginID       string
	dataDir        string
	proto          *lua.FunctionProto
	life           context.Context
	client         *http.Client
	origins        map[string]bool
	slots          chan struct{}
	pool           []*luaVM
	maxPool        int
	createdVMs     int
	reusedVMs      int
	discardedVMs   int
	settingsSchema *sdk.SettingsSchema
	settings       func() map[string]any
	env            map[string]string
	run            func(context.Context, []string, process.RunOptions) sdk.ExecResult
	readyMu        sync.Mutex
	readyKey       string
	readyValue     bool
	readyExpires   time.Time
}

func snapshotTable(tb *lua.LTable) map[string]lua.LValue {
	snap := make(map[string]lua.LValue)
	tb.ForEach(func(k, v lua.LValue) {
		if ks, ok := k.(lua.LString); ok {
			snap[string(ks)] = v
		}
	})
	return snap
}

func tableMatchesSnapshot(tb *lua.LTable, snap map[string]lua.LValue) bool {
	if tb.Metatable != lua.LNil || tb.Len() != 0 {
		return false
	}
	count := 0
	clean := true
	tb.ForEach(func(k, v lua.LValue) {
		if !clean {
			return
		}
		ks, ok := k.(lua.LString)
		if !ok {
			clean = false
			return
		}
		orig, exists := snap[string(ks)]
		if !exists || orig != v {
			clean = false
			return
		}
		count++
	})
	return clean && count == len(snap)
}

func (vm *luaVM) resetGlobalTable(tb *lua.LTable) bool {
	if tb.Metatable != lua.LNil || tb.Len() != 0 {
		return false
	}
	var extra []string
	var modified []string
	seen := 0
	dirty := false
	tb.ForEach(func(k, v lua.LValue) {
		if dirty {
			return
		}
		ks, ok := k.(lua.LString)
		if !ok {
			// gopher-lua never removes deleted entries from LTable.keys/k2i, so non-string
			// keys (tables, functions, numbers, etc.) would retain objects and grow _G.
			dirty = true
			return
		}
		name := string(ks)
		orig, exists := vm.baseGlobal[name]
		if !exists {
			if vm.seenExtraGlobals == nil {
				vm.seenExtraGlobals = make(map[string]struct{})
			}
			if _, known := vm.seenExtraGlobals[name]; !known {
				if len(vm.seenExtraGlobals) >= maxResetExtraGlobals {
					dirty = true
					return
				}
				vm.seenExtraGlobals[name] = struct{}{}
			}
			extra = append(extra, name)
			return
		}
		seen++
		if orig != v {
			modified = append(modified, name)
		}
	})
	if dirty {
		return false
	}
	for _, name := range extra {
		tb.RawSetString(name, lua.LNil)
	}
	if seen != len(vm.baseGlobal) {
		for k, orig := range vm.baseGlobal {
			if tb.RawGetString(k) != orig {
				tb.RawSetString(k, orig)
			}
		}
	} else {
		for _, k := range modified {
			tb.RawSetString(k, vm.baseGlobal[k])
		}
	}
	return true
}

func cleanLuaSettings(values map[string]any) map[string]any {
	out := make(map[string]any, len(values))
	for key, value := range values {
		if value != nil {
			out[key] = value
		}
	}
	return out
}

func newLuaVM(settings func() map[string]any) *luaVM {
	vm := &luaVM{}
	vm.values = newLuaState(context.Background(), &vm.http)
	state := vm.values.state
	state.RemoveContext()
	if settings != nil {
		values := vm.values
		vm.settingsFn = state.NewFunction(func(state *lua.LState) int {
			value, err := values.fromAny(cleanLuaSettings(settings()), &valueBudget{}, 0)
			if err != nil {
				state.RaiseError("cannot read plugin settings")
			}
			state.Push(value)
			return 1
		})
	}
	vm.tableMod = state.GetGlobal("table").(*lua.LTable)
	vm.stringMod = state.GetGlobal("string").(*lua.LTable)
	vm.mathMod = state.GetGlobal("math").(*lua.LTable)
	vm.ariadneMod = state.GetGlobal("ariadne").(*lua.LTable)
	vm.probeFn = state.GetGlobal("assert").(*lua.LFunction)
	vm.baseGlobal = snapshotTable(state.G.Global)
	vm.baseTable = snapshotTable(vm.tableMod)
	vm.baseString = snapshotTable(vm.stringMod)
	vm.baseMath = snapshotTable(vm.mathMod)
	vm.baseAriadne = snapshotTable(vm.ariadneMod)
	return vm
}

func (vm *luaVM) reset(hadSettings bool) bool {
	if vm == nil || vm.values.state == nil || vm.values.state.Dead || vm.values.state.IsClosed() {
		return false
	}
	state := vm.values.state
	state.SetTop(0)
	if state.Env != state.G.Global {
		return false
	}
	if vm.values.null.Metatable != lua.LNil ||
		vm.values.array.Metatable != lua.LNil ||
		vm.values.array.RawGetString("__metatable") != lua.LFalse ||
		state.GetMetatable(lua.LTrue) != lua.LNil ||
		state.GetMetatable(lua.LNumber(0)) != lua.LNil ||
		state.GetMetatable(lua.LString("")) != vm.stringMod ||
		state.GetMetaField(lua.LString(""), "__metatable") != lua.LNil ||
		state.GetMetatable(vm.probeFn) != lua.LNil ||
		state.GetMetatable(state) != lua.LNil {
		return false
	}
	if hadSettings {
		if vm.ariadneMod.RawGetString("settings") != vm.settingsFn {
			return false
		}
		vm.ariadneMod.RawSetString("settings", lua.LNil)
	}
	if !tableMatchesSnapshot(vm.tableMod, vm.baseTable) ||
		!tableMatchesSnapshot(vm.stringMod, vm.baseString) ||
		!tableMatchesSnapshot(vm.mathMod, vm.baseMath) ||
		!tableMatchesSnapshot(vm.ariadneMod, vm.baseAriadne) {
		return false
	}
	return vm.resetGlobalTable(state.G.Global)
}

func (vm *luaVM) close() {
	if vm == nil || vm.values.state == nil || vm.values.state.IsClosed() {
		return
	}
	vm.values.state.RemoveContext()
	vm.http = luaHTTP{}
	vm.values.state.Close()
}

func newLuaState(ctx context.Context, bridge *luaHTTP) luaValues {
	state := lua.NewState(lua.Options{
		SkipOpenLibs: true, RegistrySize: 128, RegistryMaxSize: 8192,
		RegistryGrowStep: 128, CallStackSize: 128, MinimizeStackMemory: true,
	})
	for _, library := range []lua.LGFunction{lua.OpenBase, lua.OpenTable, lua.OpenString, lua.OpenMath} {
		state.Push(state.NewFunction(library))
		state.Call(0, 0)
	}
	for _, name := range []string{"collectgarbage", "dofile", "loadfile", "load", "loadstring", "module", "require", "print", "newproxy", "_printregs"} {
		state.SetGlobal(name, lua.LNil)
	}
	state.SetContext(ctx)
	values := luaValues{state: state, array: state.NewTable(), null: state.NewUserData()}
	values.array.RawSetString("__metatable", lua.LFalse)
	api := state.NewTable()
	api.RawSetString("null", values.null)
	state.SetFuncs(api, map[string]lua.LGFunction{
		"array": func(state *lua.LState) int {
			table := state.OptTable(1, nil)
			if table == nil {
				table = state.NewTable()
			}
			table.Metatable = values.array
			state.Push(table)
			return 1
		},
		"json_encode": func(state *lua.LState) int {
			data, err := values.encode(state.Get(1))
			if err != nil {
				state.RaiseError("%s", err)
			}
			state.Push(lua.LString(string(data)))
			return 1
		},
		"json_decode": func(state *lua.LState) int {
			text := state.CheckString(1)
			if len(text) > maxLuaValue {
				state.RaiseError("JSON value exceeds 8 MiB")
			}
			value, err := values.fromJSON([]byte(text))
			if err != nil {
				state.RaiseError("%s", err)
			}
			state.Push(value)
			return 1
		},
		"url_encode": func(state *lua.LState) int {
			text := state.CheckString(1)
			if len(text) > maxLuaValue {
				state.RaiseError("string exceeds 8 MiB")
			}
			state.Push(lua.LString(hostinghttp.Component(text)))
			return 1
		},
		"base64_encode": func(state *lua.LState) int {
			text := state.CheckString(1)
			if len(text) > maxLuaValue {
				state.RaiseError("string exceeds 8 MiB")
			}
			state.Push(lua.LString(base64.StdEncoding.EncodeToString([]byte(text))))
			return 1
		},
		"now": func(state *lua.LState) int {
			state.Push(lua.LNumber(time.Now().Unix()))
			return 1
		},
		"http": func(state *lua.LState) int {
			if bridge == nil || !bridge.allowed {
				state.RaiseError("HTTP is unavailable in this plugin function")
			}
			value, err := bridge.request(values, state.CheckTable(1), state.OptFunction(2, nil))
			if err != nil {
				state.RaiseError("%s", err)
			}
			state.Push(value)
			return 1
		},
		"http_sse": func(state *lua.LState) int {
			if bridge == nil || !bridge.allowed {
				state.RaiseError("HTTP is unavailable in this plugin function")
			}
			value, err := bridge.sse(values, state.CheckTable(1), state.CheckFunction(2))
			if err != nil {
				state.RaiseError("%s", err)
			}
			state.Push(value)
			return 1
		},
		"http_tail": func(state *lua.LState) int {
			if bridge == nil || !bridge.allowed {
				state.RaiseError("HTTP is unavailable in this plugin function")
			}
			value, err := bridge.tail(values, state.CheckTable(1), state.OptTable(2, nil))
			if err != nil {
				state.RaiseError("%s", err)
			}
			state.Push(value)
			return 1
		},
		"env": func(state *lua.LState) int {
			if bridge == nil || !bridge.allowed {
				state.RaiseError("env is unavailable in this plugin function")
			}
			value, err := bridge.lookupEnv(state.CheckString(1))
			if err != nil {
				state.RaiseError("%s", err)
			}
			state.Push(value)
			return 1
		},
		"exec": func(state *lua.LState) int {
			if bridge == nil || !bridge.allowed {
				state.RaiseError("exec is unavailable in this plugin function")
			}
			value, err := bridge.exec(values, state.CheckTable(1), state.OptTable(2, nil))
			if err != nil {
				state.RaiseError("%s", err)
			}
			state.Push(value)
			return 1
		},
	})
	state.SetGlobal("ariadne", api)
	return values
}

func luaDefinition(values luaValues, proto *lua.FunctionProto) (*lua.LTable, error) {
	state := values.state
	if err := state.CallByParam(lua.P{Fn: state.NewFunctionFromProto(proto), NRet: 1, Protect: true}); err != nil {
		return nil, err
	}
	value, ok := state.Get(-1).(*lua.LTable)
	state.Pop(1)
	if !ok {
		return nil, errors.New("Lua plugin must return a table")
	}
	return value, nil
}

var luaGroups = []struct {
	name     string
	required []string
	optional []string
}{
	{"models", []string{"stream"}, []string{"models", "check", "describe", "search"}},
	{"contexts", []string{"list", "read"}, []string{"check", "browse"}},
	{"dashboards", []string{"fetch"}, nil},
	{"searches", []string{"search"}, []string{"check"}},
	{"links", []string{"match", "preview"}, nil},
	{"notifiers", []string{"send"}, []string{"check"}},
	{"status_bars", []string{"render"}, []string{"check"}},
	{"hostings", []string{"resolve", "repository"}, []string{
		"gitAuth",
		"pullRequestFor", "pullRequest", "openPullRequest", "mergePullRequest",
		"checks", "checkLog",
		"issues", "issue", "commentIssue", "setIssueState",
		"matchLink", "previewLink",
		"validateSettings",
	}},
}

func ensureHostedDirectoryField(schema *sdk.SettingsSchema, field sdk.SettingField, beforeSecret bool) error {
	if schema.Properties == nil {
		schema.Properties = map[string]sdk.SettingField{}
	}
	if existing, exists := schema.Properties[local.HostedDirectory]; exists {
		if existing.Type != "string" || !existing.Directory || existing.Secret || existing.NetworkOrigin || existing.Default != nil || len(existing.Options) > 0 {
			return fmt.Errorf("%s must be a non-secret string directory field without a default value", local.HostedDirectory)
		}
		return nil
	}
	schema.Properties[local.HostedDirectory] = field
	if len(schema.FieldOrder) > 0 && !slices.Contains(schema.FieldOrder, local.HostedDirectory) {
		if beforeSecret {
			for i, key := range schema.FieldOrder {
				if prop, ok := schema.Properties[key]; ok && prop.Secret {
					schema.FieldOrder = slices.Insert(schema.FieldOrder, i, local.HostedDirectory)
					return nil
				}
			}
		}
		schema.FieldOrder = append(schema.FieldOrder, local.HostedDirectory)
	} else if len(schema.Properties) == 1 {
		schema.FieldOrder = []string{local.HostedDirectory}
	}
	return nil
}

func compilePlugin(ctx context.Context, name string, source []byte) (plugin sdk.Plugin, err error) {
	defer func() {
		if recover() != nil {
			plugin, err = sdk.Plugin{}, errors.New("Lua plugin could not be compiled or initialized")
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	chunk, err := parse.Parse(bytes.NewReader(source), filepath.Base(name))
	if err != nil {
		return sdk.Plugin{}, err
	}
	proto, err := lua.Compile(chunk, filepath.Base(name))
	if err != nil {
		return sdk.Plugin{}, err
	}
	values := newLuaState(ctx, nil)
	defer values.state.Close()
	definition, err := luaDefinition(values, proto)
	if err != nil {
		return sdk.Plugin{}, err
	}
	if definition.RawGetString("version") != lua.LNumber(1) {
		return sdk.Plugin{}, errors.New("Lua plugin version must be 1")
	}
	id, ok := definition.RawGetString("id").(lua.LString)
	if !ok || !pluginID.MatchString(string(id)) {
		return sdk.Plugin{}, errors.New("Lua plugin requires a valid id")
	}
	var title sdk.LocalizedText
	if err := values.decode(definition.RawGetString("name"), &title); err != nil || textutil.Trim(title["zh-CN"]) == "" {
		return sdk.Plugin{}, errors.New("Lua plugin requires a Chinese display name")
	}
	origins := map[string]bool{}
	if network := definition.RawGetString("network"); network != lua.LNil {
		var addresses []string
		if err := values.decode(network, &addresses); err != nil || len(addresses) > 16 {
			return sdk.Plugin{}, errors.New("network must be an array of at most 16 HTTP origins")
		}
		for _, raw := range addresses {
			address, err := url.Parse(raw)
			if err != nil || len(raw) > 1024 || httpOrigin(address) == "" || address.RawQuery != "" ||
				address.ForceQuery || address.Fragment != "" || (address.Path != "" && address.Path != "/") {
				return sdk.Plugin{}, errors.New("network entries must be HTTP origins without paths, queries or credentials")
			}
			origins[httpOrigin(address)] = true
		}
	}
	hasReady := false
	if raw := definition.RawGetString("ready"); raw != lua.LNil {
		if _, ok := raw.(*lua.LFunction); !ok {
			return sdk.Plugin{}, errors.New("Lua plugin ready must be a function")
		}
		hasReady = true
	}
	hasValidateSettings := false
	if raw := definition.RawGetString("validateSettings"); raw != lua.LNil {
		if _, ok := raw.(*lua.LFunction); !ok {
			return sdk.Plugin{}, errors.New("Lua plugin validateSettings must be a function")
		}
		hasValidateSettings = true
	}
	providers, err := luaProviders(values, definition)
	if err != nil {
		return sdk.Plugin{}, err
	}
	var schema *sdk.SettingsSchema
	if raw := definition.RawGetString("settings"); raw != lua.LNil {
		if err := values.decode(raw, &schema); err != nil || schema == nil {
			return sdk.Plugin{}, errors.New("invalid plugin settings schema")
		}
	}
	hasHosting := slices.ContainsFunc(providers, func(provider luaProvider) bool { return provider.group == "hostings" })
	if hasHosting {
		if schema == nil {
			schema = &sdk.SettingsSchema{Type: "object", Properties: map[string]sdk.SettingField{}}
		}
		if err := ensureHostedDirectoryField(schema, local.DefaultHostedDirectoryField(), false); err != nil {
			return sdk.Plugin{}, err
		}
	}
	var activeProgram atomic.Pointer[luaProgram]
	compiled := sdk.Plugin{ID: string(id), Name: title, Settings: schema}
	if hasReady {
		compiled.SettingsReady = func(ctx context.Context, values map[string]any) bool {
			program := activeProgram.Load()
			if program == nil {
				return false
			}
			return program.settingsReady(ctx, values)
		}
	}
	if hasValidateSettings || schemaHasNetworkOrigin(schema) {
		compiled.ValidateSettings = func(values map[string]any) error {
			if schema != nil {
				if err := validateNetworkOriginSettings(*schema, values); err != nil {
					return err
				}
			}
			if !hasValidateSettings {
				return nil
			}
			program := activeProgram.Load()
			if program == nil {
				return errors.New("Lua plugin has been unloaded")
			}
			return program.validatePluginSettings(values)
		}
	}
	compiled.Setup = func(_ context.Context, pc sdk.PluginContext) (func(context.Context) error, error) {
		program := &luaProgram{
			pluginID:       string(id),
			dataDir:        pc.DataDir,
			proto:          proto,
			life:           pc.Context,
			client:         newPluginHTTP(),
			origins:        origins,
			slots:          make(chan struct{}, luaPoolSize),
			maxPool:        luaPoolSize,
			settingsSchema: schema,
			settings:       pc.Settings,
		}
		activeProgram.Store(program)
		if err := pc.OnDispose(func(ctx context.Context) error {
			activeProgram.CompareAndSwap(program, nil)
			return program.close(ctx)
		}); err != nil {
			activeProgram.CompareAndSwap(program, nil)
			return nil, err
		}
		for _, provider := range providers {
			if err := program.install(pc, provider); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	return compiled, nil
}

func luaProviders(values luaValues, definition *lua.LTable) ([]luaProvider, error) {
	var providers []luaProvider
	metadataBytes := 0
	for _, group := range luaGroups {
		raw := definition.RawGetString(group.name)
		if raw == lua.LNil {
			continue
		}
		list, ok := raw.(*lua.LTable)
		if !ok || list.Len() > 16 {
			return nil, fmt.Errorf("%s must be an array of providers", group.name)
		}
		count := 0
		list.ForEach(func(_, _ lua.LValue) { count++ })
		if count != list.Len() || len(providers)+count > 16 {
			return nil, errors.New("Lua plugin must declare at most 16 providers in consecutive arrays")
		}
		for i := 1; i <= count; i++ {
			entry, ok := list.RawGetInt(i).(*lua.LTable)
			if !ok {
				return nil, fmt.Errorf("%s[%d] must be a table", group.name, i)
			}
			kind, ok := entry.RawGetString("kind").(lua.LString)
			if !ok || !pluginID.MatchString(string(kind)) {
				return nil, fmt.Errorf("%s[%d] requires a valid kind", group.name, i)
			}
			provider := luaProvider{group: group.name, kind: string(kind), index: i, methods: map[string]bool{}}
			provider.needsPluginSettings = entry.RawGetString("requiresPluginSettings") == lua.LTrue
			if err := values.decode(entry.RawGetString("title"), &provider.title); err != nil || textutil.Trim(provider.title["zh-CN"]) == "" {
				return nil, fmt.Errorf("%s requires a Chinese title", kind)
			}
			provider.settings = sdk.SettingsSchema{Type: "object", Properties: map[string]sdk.SettingField{}}
			if raw := entry.RawGetString("settings"); raw != lua.LNil {
				data, err := values.encode(raw)
				metadataBytes += len(data)
				if err != nil || json.Unmarshal(data, &provider.settings) != nil || provider.settings.Type != "object" {
					return nil, fmt.Errorf("%s has an invalid settings schema", kind)
				}
				for _, field := range provider.settings.Properties {
					if field.Secret && field.Default != nil {
						return nil, fmt.Errorf("%s cannot declare a default value for a secret field", kind)
					}
					if field.NetworkOrigin {
						if field.Type != "string" || field.Secret || field.Directory {
							return nil, fmt.Errorf("%s networkOrigin must be used on a non-secret string field", kind)
						}
						if field.Default != nil {
							def, ok := field.Default.(string)
							if !ok {
								return nil, fmt.Errorf("%s has an invalid networkOrigin default", kind)
							}
							if textutil.Trim(def) != "" {
								if _, ok := parseNetworkOrigin(def); !ok {
									return nil, fmt.Errorf("%s has an invalid networkOrigin default", kind)
								}
							}
						}
						provider.hasNetworkOrigin = true
					}
				}
			}
			if group.name == "models" {
				if raw := entry.RawGetString("capabilities"); raw != lua.LNil {
					if err := values.decode(raw, &provider.capabilities); err != nil {
						return nil, fmt.Errorf("%s has invalid capabilities", kind)
					}
					switch provider.capabilities.ReasoningScope {
					case "", sdk.ReasoningScopeModel, sdk.ReasoningScopeProvider:
					default:
						return nil, fmt.Errorf("%s has an unsupported reasoningScope", kind)
					}
				}
			}
			if group.name == "status_bars" {
				if raw := entry.RawGetString("scope"); raw != lua.LNil {
					scope, ok := raw.(lua.LString)
					if !ok {
						return nil, fmt.Errorf("%s has an invalid scope", kind)
					}
					switch string(scope) {
					case "all", "thread", "coordinator":
						provider.scope = string(scope)
					default:
						return nil, fmt.Errorf("%s has an unsupported scope", kind)
					}
				}
				if raw := entry.RawGetString("cacheScope"); raw != lua.LNil {
					cacheScope, ok := raw.(lua.LString)
					if !ok {
						return nil, fmt.Errorf("%s has an invalid cacheScope", kind)
					}
					switch string(cacheScope) {
					case "global", "project", "conversation":
						provider.cacheScope = string(cacheScope)
					default:
						return nil, fmt.Errorf("%s has an unsupported cacheScope", kind)
					}
				}
				if raw := entry.RawGetString("minIntervalSec"); raw != lua.LNil {
					sec, ok := raw.(lua.LNumber)
					if !ok || sec < 0 || sec > 86400 {
						return nil, fmt.Errorf("%s has an invalid minIntervalSec", kind)
					}
					provider.minIntervalSec = int(sec)
				}
				if raw := entry.RawGetString("events"); raw != lua.LNil {
					var events []string
					if err := values.decode(raw, &events); err != nil || len(events) > 32 {
						return nil, fmt.Errorf("%s has an invalid events list", kind)
					}
					for _, eventName := range events {
						metadataBytes += len(eventName)
					}
					provider.events = events
				}
				provider.usesNetwork = entry.RawGetString("usesNetwork") == lua.LTrue
			}
			if group.name == "hostings" || group.name == "contexts" {
				if raw := entry.RawGetString("pluginFields"); raw != lua.LNil {
					var fields []string
					if err := values.decode(raw, &fields); err != nil || len(fields) > 16 {
						return nil, fmt.Errorf("%s has invalid pluginFields", kind)
					}
					for _, fieldName := range fields {
						if textutil.Trim(fieldName) == "" {
							return nil, fmt.Errorf("%s has an empty pluginFields entry", kind)
						}
						metadataBytes += len(fieldName)
					}
					provider.pluginFields = fields
				}
			}
			if group.name == "hostings" {
				if err := ensureHostedDirectoryField(&provider.settings, local.HostedDirectoryField(), true); err != nil {
					return nil, fmt.Errorf("%s %w", kind, err)
				}
				if raw := entry.RawGetString("linkTitle"); raw != lua.LNil {
					var linkTitle sdk.LocalizedText
					if err := values.decode(raw, &linkTitle); err != nil || textutil.Trim(linkTitle["zh-CN"]) == "" {
						return nil, fmt.Errorf("%s has an invalid linkTitle", kind)
					}
					provider.linkTitle = linkTitle
					for locale, text := range linkTitle {
						metadataBytes += len(locale) + len(text)
					}
				}
			}
			if text, ok := entry.RawGetString("description").(lua.LString); ok {
				provider.description = string(text)
			} else if raw := entry.RawGetString("description"); raw != lua.LNil {
				var localized sdk.LocalizedText
				if err := values.decode(raw, &localized); err != nil {
					return nil, fmt.Errorf("%s has an invalid description", kind)
				}
				provider.localizedDesc = localized
				for locale, text := range localized {
					metadataBytes += len(locale) + len(text)
				}
			}
			for locale, title := range provider.title {
				metadataBytes += len(locale) + len(title)
			}
			metadataBytes += len(provider.description)
			if metadataBytes > 128<<10 {
				return nil, errors.New("Lua plugin provider metadata exceeds 128 KiB")
			}
			for _, method := range group.required {
				if _, ok := entry.RawGetString(method).(*lua.LFunction); !ok {
					return nil, fmt.Errorf("%s.%s must be a function", kind, method)
				}
				provider.methods[method] = true
			}
			for _, method := range group.optional {
				raw := entry.RawGetString(method)
				if raw == lua.LNil {
					continue
				}
				if _, ok := raw.(*lua.LFunction); !ok {
					return nil, fmt.Errorf("%s.%s must be a function", kind, method)
				}
				provider.methods[method] = true
			}
			if group.name == "hostings" && provider.methods["matchLink"] != provider.methods["previewLink"] {
				return nil, fmt.Errorf("%s must declare both matchLink and previewLink together", kind)
			}
			providers = append(providers, provider)
		}
	}
	if len(providers) == 0 {
		return nil, errors.New("Lua plugin declares no providers")
	}
	return providers, nil
}

func (program *luaProgram) close(ctx context.Context) error {
	program.mu.Lock()
	program.proto = nil
	program.origins = nil
	client := program.client
	program.client = nil
	idle := program.pool
	program.pool = nil
	program.mu.Unlock()
	for _, vm := range idle {
		vm.close()
	}
	if client != nil {
		client.CloseIdleConnections()
	}
	done := make(chan struct{})
	go func() {
		program.active.Wait()
		if client != nil {
			client.CloseIdleConnections()
		}
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (program *luaProgram) releaseVM(vm *luaVM, reusable, hadSettings bool) {
	if vm == nil {
		return
	}
	vm.values.state.RemoveContext()
	vm.http = luaHTTP{}
	if !reusable || !vm.reset(hadSettings) {
		vm.close()
		program.mu.Lock()
		program.discardedVMs++
		program.mu.Unlock()
		return
	}
	program.mu.Lock()
	if program.proto == nil || len(program.pool) >= program.maxPool {
		program.discardedVMs++
		program.mu.Unlock()
		vm.close()
		return
	}
	program.pool = append(program.pool, vm)
	program.mu.Unlock()
}

func collectSchemaSecrets(schema *sdk.SettingsSchema, values map[string]any) []string {
	if schema == nil || len(values) == 0 {
		return nil
	}
	var out []string
	for key, field := range schema.Properties {
		if !field.Secret {
			continue
		}
		if raw, ok := values[key].(string); ok {
			if trimmed := textutil.Trim(raw); trimmed != "" {
				out = append(out, trimmed)
			}
		}
	}
	return out
}

func (program *luaProgram) secretValues(provider *luaProvider, callSettings map[string]any) []string {
	var out []string
	if program.settingsSchema != nil && program.settings != nil {
		out = append(out, collectSchemaSecrets(program.settingsSchema, program.settings())...)
	}
	if provider != nil && len(callSettings) > 0 {
		out = append(out, collectSchemaSecrets(&provider.settings, callSettings)...)
	}
	return out
}

func (program *luaProgram) invoke(ctx context.Context, budget time.Duration, allowIO bool, private []string, lookup func(*lua.LTable) (*lua.LFunction, error), run func(luaValues, *lua.LFunction) error) (err error) {
	select {
	case luaCalls <- struct{}{}:
		defer func() { <-luaCalls }()
	default:
		return errLuaBusy
	}
	select {
	case program.slots <- struct{}{}:
		defer func() { <-program.slots }()
	default:
		return errLuaBusy
	}
	program.mu.Lock()
	proto, client, env, runCmd := program.proto, program.client, program.env, program.run
	var vm *luaVM
	if proto != nil {
		program.active.Add(1)
		if n := len(program.pool); n > 0 {
			vm = program.pool[n-1]
			program.pool[n-1] = nil
			program.pool = program.pool[:n-1]
			program.reusedVMs++
		}
	}
	program.mu.Unlock()
	if proto == nil {
		return errors.New("Lua plugin has been unloaded")
	}
	defer program.active.Done()
	ctx, cancel := context.WithTimeout(ctx, budget)
	stop := context.AfterFunc(program.life, cancel)
	defer cancel()
	defer stop()
	if program.life.Err() != nil {
		if vm != nil {
			program.releaseVM(vm, true, false)
		}
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		if vm != nil {
			program.releaseVM(vm, true, false)
		}
		return err
	}
	if vm == nil {
		vm = newLuaVM(program.settings)
		program.mu.Lock()
		program.createdVMs++
		program.mu.Unlock()
	}
	reusable := false
	hadSettings := false
	defer func() {
		panicked := false
		if cause := recover(); cause != nil {
			panicked = true
			err = errors.New("Lua plugin runtime panic")
		}
		program.releaseVM(vm, reusable && !panicked && err == nil && ctx.Err() == nil && program.life.Err() == nil, hadSettings)
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if err != nil {
			msg := err.Error()
			if len(private) > 0 {
				msg = secrets.Redact(msg, private)
			}
			err = errors.New(strings.Clone(textutil.HeadUnits(msg, 1024)))
		}
	}()
	vm.http = luaHTTP{client: client, env: env, run: runCmd}
	vm.values.state.SetContext(ctx)
	definition, err := luaDefinition(vm.values, proto)
	if err != nil {
		return err
	}
	if vm.settingsFn != nil {
		vm.ariadneMod.RawSetString("settings", vm.settingsFn)
		hadSettings = true
	}
	fn, err := lookup(definition)
	if err != nil {
		return err
	}
	vm.http.allowed = allowIO
	if err := run(vm.values, fn); err != nil {
		return err
	}
	reusable = true
	return nil
}

func lookupProviderMethod(definition *lua.LTable, provider luaProvider, method string) (*lua.LFunction, error) {
	group, ok := definition.RawGetString(provider.group).(*lua.LTable)
	if !ok {
		return nil, errors.New("Lua plugin provider declaration changed")
	}
	entry, ok := group.RawGetInt(provider.index).(*lua.LTable)
	if !ok || entry.RawGetString("kind") != lua.LString(provider.kind) {
		return nil, errors.New("Lua plugin provider declaration changed")
	}
	fn, ok := entry.RawGetString(method).(*lua.LFunction)
	if !ok {
		return nil, errors.New("Lua plugin provider function changed")
	}
	return fn, nil
}

func (program *luaProgram) call(ctx context.Context, provider luaProvider, method string, budget time.Duration, allowHTTP bool, callSettings map[string]any, run func(luaValues, *lua.LFunction) error) error {
	return program.invoke(ctx, budget, allowHTTP, program.secretValues(&provider, callSettings), func(definition *lua.LTable) (*lua.LFunction, error) {
		return lookupProviderMethod(definition, provider, method)
	}, run)
}

func (program *luaProgram) callTopLevel(ctx context.Context, method string, budget time.Duration, allowIO bool, private []string, run func(luaValues, *lua.LFunction) error) error {
	return program.invoke(ctx, budget, allowIO, private, func(definition *lua.LTable) (*lua.LFunction, error) {
		fn, ok := definition.RawGetString(method).(*lua.LFunction)
		if !ok {
			return nil, errors.New("Lua plugin function changed")
		}
		return fn, nil
	}, run)
}

func luaArgs(values luaValues, args []any) ([]lua.LValue, error) {
	result := make([]lua.LValue, 0, len(args))
	budget := &valueBudget{}
	for _, item := range args {
		arg, err := values.fromAny(item, budget, 0)
		if err != nil {
			return nil, err
		}
		result = append(result, arg)
	}
	return result, nil
}

func (program *luaProgram) resultWithBudget(ctx context.Context, provider luaProvider, method string, budget time.Duration, allowHTTP bool, callSettings map[string]any, out any, args ...any) error {
	return program.call(ctx, provider, method, budget, allowHTTP, callSettings, func(values luaValues, fn *lua.LFunction) error {
		input, err := luaArgs(values, args)
		if err != nil {
			return err
		}
		state := values.state
		if err := state.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, input...); err != nil {
			return err
		}
		ret := state.Get(-1)
		state.Pop(1)
		return values.decode(ret, out)
	})
}

func (program *luaProgram) topLevelResult(ctx context.Context, method string, budget time.Duration, allowIO bool, private []string, out any, args ...any) error {
	return program.callTopLevel(ctx, method, budget, allowIO, private, func(values luaValues, fn *lua.LFunction) error {
		input, err := luaArgs(values, args)
		if err != nil {
			return err
		}
		state := values.state
		if err := state.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, input...); err != nil {
			return err
		}
		ret := state.Get(-1)
		state.Pop(1)
		return values.decode(ret, out)
	})
}

func (program *luaProgram) settingsReady(ctx context.Context, values map[string]any) bool {
	clean := cleanLuaSettings(values)
	encoded, err := json.Marshal(clean)
	if err != nil {
		return false
	}
	key := string(encoded)
	now := time.Now()
	program.readyMu.Lock()
	if program.readyKey == key && now.Before(program.readyExpires) {
		cached := program.readyValue
		program.readyMu.Unlock()
		return cached
	}
	program.readyMu.Unlock()

	var ready bool
	private := collectSchemaSecrets(program.settingsSchema, clean)
	if err := program.topLevelResult(ctx, "ready", 2*time.Second, true, private, &ready, clean); err != nil {
		return false
	}
	program.readyMu.Lock()
	program.readyKey = key
	program.readyValue = ready
	program.readyExpires = time.Now().Add(5 * time.Second)
	program.readyMu.Unlock()
	return ready
}

func decodeLuaValidationResult(raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("true")) {
		return nil
	}
	if bytes.Equal(trimmed, []byte("false")) {
		return domainerr.New("error.invalidBody", map[string]any{"reason": "invalid settings"})
	}
	if trimmed[0] == '"' {
		var message string
		if err := json.Unmarshal(trimmed, &message); err == nil {
			message = textutil.Trim(message)
			if message == "" {
				return nil
			}
			return domainerr.New("error.invalidBody", map[string]any{"reason": message})
		}
	}
	if trimmed[0] == '{' {
		var result struct {
			OK      *bool             `json:"ok"`
			Error   string            `json:"error"`
			Message sdk.LocalizedText `json:"message"`
		}
		if err := json.Unmarshal(trimmed, &result); err == nil && result.OK != nil && !*result.OK {
			msg := textutil.Trim(result.Error)
			if msg == "" {
				msg = textutil.Trim(result.Message["zh-CN"])
			}
			if msg == "" {
				msg = textutil.Trim(result.Message["en"])
			}
			if msg == "" {
				msg = "invalid settings"
			}
			return domainerr.New("error.invalidBody", map[string]any{"reason": msg})
		}
	}
	return nil
}

func (program *luaProgram) validatePluginSettings(values map[string]any) error {
	var raw json.RawMessage
	clean := cleanLuaSettings(values)
	private := collectSchemaSecrets(program.settingsSchema, clean)
	if err := program.topLevelResult(context.Background(), "validateSettings", 100*time.Millisecond, false, private, &raw, clean); err != nil {
		var known *domainerr.Error
		if errors.As(err, &known) {
			return err
		}
		return domainerr.New("error.invalidBody", map[string]any{"reason": err.Error()})
	}
	return decodeLuaValidationResult(raw)
}

func (program *luaProgram) result(ctx context.Context, provider luaProvider, method string, callSettings map[string]any, out any, args ...any) error {
	budget, allowIO := 30*time.Second, true
	switch method {
	case "match", "matchLink", "describe", "resolve", "validateSettings":
		budget, allowIO = 100*time.Millisecond, false
	case "preview", "previewLink":
		budget, allowIO = 10*time.Second, true
	}
	return program.resultWithBudget(ctx, provider, method, budget, allowIO, callSettings, out, args...)
}
