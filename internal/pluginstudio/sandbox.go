// Package pluginstudio runs Web-authored status items independently of trusted
// path plugins. Drafts never pass through the plugin host or its I/O bridges.
package pluginstudio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime/debug"
	"strings"
	"time"
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/parse"

	"github.com/daidr/Ariadne/internal/process"
	"github.com/daidr/Ariadne/sdk"
)

const WorkerArg = "--render-web-status-item"
const MaxSource = 16 << 10

type input struct {
	Source  string
	Metrics *sdk.StatusBarMetricsContext
	Test    bool
}

type Result struct {
	Name       string
	Items      []sdk.StatusBarItem
	Diagnostic string
}

var slots = make(chan struct{}, 3)
var errWorkerBusy = errors.New("status item workers busy")

// Each invocation gets fresh globals, no inherited environment or paths, and
// only scalar metrics. The parent owns the deadline, even during compilation.
func execute(ctx context.Context, in input) (Result, error) {
	queue, release := context.WithTimeout(ctx, 400*time.Millisecond)
	defer release()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-queue.Done():
		return Result{}, errWorkerBusy
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		return Result{}, err
	}
	data, err := json.Marshal(in)
	if err != nil {
		return Result{}, err
	}
	cmd := exec.CommandContext(ctx, exe, WorkerArg)
	process.HideConsole(cmd)
	cmd.Env = []string{"GOMAXPROCS=1", "GORACE=atexit_sleep_ms=0"}
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	var r Result
	if err != nil || len(out) > 64<<10 || json.Unmarshal(out, &r) != nil {
		return r, errors.New("status item worker failed")
	}
	return r, nil
}

// RunWorker is called before the server, settings and other plugins initialize.
func RunWorker(r io.Reader, w io.Writer) error {
	debug.SetMemoryLimit(48 << 20)
	var in input
	if err := json.NewDecoder(io.LimitReader(r, 128<<10)).Decode(&in); err != nil {
		return err
	}
	result, err := evaluate(in)
	if err != nil {
		result = Result{Diagnostic: strings.ToValidUTF8(strings.SplitN(err.Error(), "\n", 2)[0], "?")}
	}
	return json.NewEncoder(w).Encode(result)
}

// Lua's ordinary libraries include filesystem access, loaders, unbounded
// string replication and large format widths. Expose only numeric helpers.
var formatPattern = regexp.MustCompile(`^([^%]|%%|%[+ 0-]?[0-9]?(\.[0-9])?[dfsgeE])+\z`)

func format(l *lua.LState) int {
	pattern := l.CheckString(1)
	if len(pattern) > 128 || !formatPattern.MatchString(pattern) || l.GetTop() > 9 {
		l.RaiseError("invalid or oversized string.format")
	}
	var args []any
	// Format numeric integer verbs as integers, matching Lua, not Go's float64.
	index := 2
	for _, match := range verbs.FindAllString(pattern, -1) {
		if match == "%%" {
			continue
		}
		switch match[len(match)-1] {
		case 's':
			args = append(args, l.CheckString(index))
		case 'd':
			args = append(args, l.CheckInt(index))
		default:
			args = append(args, float64(l.CheckNumber(index)))
		}
		index++
	}
	if index != l.GetTop()+1 {
		l.RaiseError("wrong argument count for string.format")
	}
	s := fmt.Sprintf(pattern, args...)
	if len(s) > 512 {
		l.RaiseError("formatted value too long")
	}
	l.Push(lua.LString(s))
	return 1
}

var verbs = regexp.MustCompile(`%%|%[+ 0-]?[0-9]?(\.[0-9])?[dfsgeE]`)

func evaluate(in input) (result Result, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("invalid status item")
		}
	}()
	if len(in.Source) > MaxSource {
		return result, errors.New("plugin.lua exceeds 16 KiB")
	}
	tree, err := parse.Parse(strings.NewReader(in.Source), "plugin.lua")
	if err != nil {
		return result, err
	}
	if err = checkStatements(tree); err != nil {
		return result, err
	}
	proto, err := lua.Compile(tree, "plugin.lua")
	if err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	l := lua.NewState(lua.Options{SkipOpenLibs: true, RegistrySize: 256, RegistryMaxSize: 2048, RegistryGrowStep: 128, CallStackSize: 32})
	defer l.Close()
	l.SetContext(ctx)
	l.Push(l.NewFunction(lua.OpenMath))
	l.Call(0, 0)
	l.SetGlobal("string", l.SetFuncs(l.NewTable(), map[string]lua.LGFunction{"format": format}))
	if err = l.CallByParam(lua.P{Fn: l.NewFunctionFromProto(proto), NRet: 1, Protect: true}); err != nil {
		return result, err
	}
	def, err := fields(l.Get(-1), "version", "id", "name", "status_bars")
	if err != nil {
		return result, err
	}
	if def.RawGetString("version") != lua.LNumber(1) {
		return result, errors.New("expected version = 1")
	}
	name, err := fields(def.RawGetString("name"), "zh-CN", "en")
	if err != nil {
		return result, err
	}
	title, ok := name.RawGetString("zh-CN").(lua.LString)
	if !ok || strings.TrimSpace(string(title)) == "" || len(title) > 128 || !utf8.ValidString(string(title)) {
		return result, errors.New("expected name['zh-CN']")
	}
	result.Name = string(title)
	bars, ok := def.RawGetString("status_bars").(*lua.LTable)
	if !ok || bars.Len() != 1 {
		return result, errors.New("expected one status_bars provider")
	}
	key, _ := bars.Next(lua.LNil)
	if next, _ := bars.Next(key); next != lua.LNil {
		return result, errors.New("expected one status_bars provider")
	}
	entry, err := fields(bars.RawGetInt(1), "kind", "title", "render")
	if err != nil {
		return result, err
	}
	id, ok := def.RawGetString("id").(lua.LString)
	if !ok || !validID.MatchString(string(id)) || entry.RawGetString("kind") != id {
		return result, errors.New("kind must match the plugin id")
	}
	providerTitle, ok := entry.RawGetString("title").(*lua.LTable)
	if !ok || providerTitle.RawGetString("zh-CN") != title {
		return result, errors.New("use title = name")
	}
	render, ok := entry.RawGetString("render").(*lua.LFunction)
	if !ok || render.IsG {
		return result, errors.New("missing render function")
	}
	if in.Test {
		for _, sample := range []*sdk.StatusBarMetricsContext{nil, {TPS: new(4.0)}, {TPS: new(48.0)}} {
			if _, err = renderItem(l, render, sample); err != nil {
				return result, err
			}
		}
	}
	result.Items, err = renderItem(l, render, in.Metrics)
	return result, err
}

var validID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func fields(value lua.LValue, allowed ...string) (*lua.LTable, error) {
	table, ok := value.(*lua.LTable)
	if !ok {
		return nil, fmt.Errorf("expected table with %s", strings.Join(allowed, ", "))
	}
	for k, _ := table.Next(lua.LNil); k != lua.LNil; k, _ = table.Next(k) {
		found := false
		for _, key := range allowed {
			if k == lua.LString(key) {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("unsupported field: %.64s", k.String())
		}
	}
	return table, nil
}

func renderItem(l *lua.LState, fn *lua.LFunction, m *sdk.StatusBarMetricsContext) ([]sdk.StatusBarItem, error) {
	ctx := l.NewTable()
	if m != nil {
		raw, _ := json.Marshal(m)
		var values map[string]any
		_ = json.Unmarshal(raw, &values)
		metrics := l.NewTable()
		for _, k := range []string{"tps", "ttftMs", "avgTps", "liveTps", "stepDurationMs", "turnDurationMs", "waitingFirstTokenMs", "streaming", "steps", "outputTokens"} {
			v := values[k]
			switch x := v.(type) {
			case float64:
				metrics.RawSetString(k, lua.LNumber(x))
			case bool:
				metrics.RawSetString(k, lua.LBool(x))
			}
		}
		ctx.RawSetString("metrics", metrics)
	}
	if err := l.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, ctx, l.NewTable()); err != nil {
		return nil, err
	}
	defer l.Pop(1)
	if l.Get(-1) == lua.LNil {
		return nil, nil
	}
	t, err := fields(l.Get(-1), "id", "text", "icon", "tone", "align", "tooltip")
	if err != nil {
		return nil, err
	}
	var item sdk.StatusBarItem
	for key, p := range map[string]*string{"id": &item.ID, "text": &item.Text, "icon": &item.Icon, "tone": &item.Tone, "align": &item.Align, "tooltip": &item.Tooltip} {
		if v := t.RawGetString(key); v != lua.LNil {
			s, ok := v.(lua.LString)
			if !ok || len(s) > 1024 || !utf8.ValidString(string(s)) {
				return nil, fmt.Errorf("invalid %s", key)
			}
			*p = string(s)
		}
	}
	if strings.TrimSpace(item.Text) == "" {
		return nil, nil
	}
	return []sdk.StatusBarItem{item}, nil
}
