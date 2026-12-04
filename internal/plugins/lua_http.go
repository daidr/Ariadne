package plugins

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/hostinghttp"
	"github.com/daidr/Ariadne/internal/modelhttp"
	"github.com/daidr/Ariadne/internal/process"
	"github.com/daidr/Ariadne/internal/textutil"
	"github.com/daidr/Ariadne/sdk"
	lua "github.com/yuin/gopher-lua"
)

func httpOrigin(address *url.URL) string {
	if address == nil || address.User != nil || address.Hostname() == "" || address.Opaque != "" ||
		(address.Scheme != "http" && address.Scheme != "https") {
		return ""
	}
	port := address.Port()
	if port == "" {
		port = "443"
		if address.Scheme == "http" {
			port = "80"
		}
	}
	return address.Scheme + "://" + strings.ToLower(address.Hostname()) + ":" + port
}

func parseNetworkOrigin(raw string) (string, bool) {
	trimmed := textutil.Trim(raw)
	if trimmed == "" || len(trimmed) > 2048 || strings.ContainsAny(trimmed, "\x00\r\n") {
		return "", false
	}
	address, err := url.Parse(trimmed)
	if err != nil || address.RawQuery != "" || address.ForceQuery || address.Fragment != "" {
		return "", false
	}
	origin := httpOrigin(address)
	return origin, origin != ""
}

func validateNetworkOriginSettings(schema sdk.SettingsSchema, values map[string]any) error {
	for key, field := range schema.Properties {
		if !field.NetworkOrigin {
			continue
		}
		raw, exists := values[key]
		if !exists || raw == nil {
			continue
		}
		value, ok := raw.(string)
		if !ok {
			return domainerr.New("error.invalidBody", map[string]any{"reason": key})
		}
		if textutil.Trim(value) == "" {
			continue
		}
		if _, ok := parseNetworkOrigin(value); !ok {
			return domainerr.New("error.invalidBody", map[string]any{"reason": key})
		}
	}
	return nil
}

const (
	maxLuaHTTPCalls   = 32
	maxLuaExecCalls   = 8
	maxLuaExecStdout  = 64 << 10
	maxLuaExecStderr  = 16 << 10
	defaultLuaTailMax = 20_000
)

func newPluginHTTP() *http.Client {
	transport := &http.Transport{
		MaxIdleConns:           4,
		MaxIdleConnsPerHost:    2,
		IdleConnTimeout:        30 * time.Second,
		TLSHandshakeTimeout:    10 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
	}
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

type luaHTTP struct {
	client    *http.Client
	allowed   bool
	calls     int
	bytes     int
	execCalls int
	env       map[string]string
	run       func(context.Context, []string, process.RunOptions) sdk.ExecResult
}

type luaHTTPParams struct {
	URL     string            `json:"url"`
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

func (bridge *luaHTTP) decodeParams(values luaValues, input *lua.LTable) (luaHTTPParams, *url.URL, error) {
	bridge.calls++
	if bridge.calls > maxLuaHTTPCalls {
		return luaHTTPParams{}, nil, errors.New("plugin exceeded HTTP request limit")
	}
	var params luaHTTPParams
	if err := values.decode(input, &params); err != nil {
		return luaHTTPParams{}, nil, err
	}
	address, err := url.Parse(params.URL)
	if err != nil || httpOrigin(address) == "" {
		return luaHTTPParams{}, nil, errors.New("plugin HTTP request requires an http or https URL without credentials")
	}
	if len(params.URL) > 8192 || len(params.Headers) > 64 {
		return luaHTTPParams{}, nil, errors.New("plugin HTTP request is too large")
	}
	if params.Method == "" {
		params.Method = http.MethodGet
	}
	switch params.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return luaHTTPParams{}, nil, errors.New("unsupported plugin HTTP method")
	}
	headerBytes := 0
	for key, value := range params.Headers {
		headerBytes += len(key) + len(value)
	}
	bridge.bytes += len(params.Body)
	if headerBytes > 32<<10 || bridge.bytes > 2*maxLuaValue {
		return luaHTTPParams{}, nil, errors.New("plugin exceeded HTTP data limit")
	}
	return params, address, nil
}

func luaResponseTable(state *lua.LState, res *http.Response) *lua.LTable {
	response := state.CreateTable(0, 3)
	response.RawSetString("status", lua.LNumber(res.StatusCode))
	headers := state.CreateTable(0, len(res.Header))
	for key, vals := range res.Header {
		headers.RawSetString(strings.ToLower(key), lua.LString(strings.Join(vals, ", ")))
	}
	response.RawSetString("headers", headers)
	return response
}

func (bridge *luaHTTP) doRequest(values luaValues, input *lua.LTable) (*http.Response, *lua.LTable, error) {
	params, _, err := bridge.decodeParams(values, input)
	if err != nil {
		return nil, nil, err
	}
	state := values.state
	req, err := http.NewRequestWithContext(state.Context(), params.Method, params.URL, strings.NewReader(params.Body))
	if err != nil {
		return nil, nil, errors.New("invalid plugin HTTP request")
	}
	for key, value := range params.Headers {
		req.Header.Set(key, value)
	}
	res, err := bridge.client.Do(req)
	if err != nil {
		if state.Context().Err() != nil {
			return nil, nil, state.Context().Err()
		}
		return nil, nil, errors.New("plugin HTTP request failed")
	}
	return res, luaResponseTable(state, res), nil
}

func (bridge *luaHTTP) readBody(body io.Reader) (string, error) {
	var text strings.Builder
	received := 0
	buffer := make([]byte, 16<<10)
	for {
		n, readErr := body.Read(buffer)
		received += n
		bridge.bytes += n
		if received > maxLuaValue || bridge.bytes > 2*maxLuaValue {
			return "", errors.New("plugin exceeded HTTP response limit")
		}
		if n > 0 {
			text.Write(buffer[:n])
		}
		if errors.Is(readErr, io.EOF) {
			return text.String(), nil
		}
		if readErr != nil {
			return "", errors.New("plugin HTTP response ended prematurely")
		}
	}
}

func (bridge *luaHTTP) request(values luaValues, input *lua.LTable, callback *lua.LFunction) (lua.LValue, error) {
	res, response, err := bridge.doRequest(values, input)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if callback == nil {
		text, err := bridge.readBody(res.Body)
		if err != nil {
			return nil, err
		}
		response.RawSetString("body", lua.LString(text))
		return response, nil
	}
	state := values.state
	received := 0
	buffer := make([]byte, 16<<10)
	for {
		n, readErr := res.Body.Read(buffer)
		received += n
		bridge.bytes += n
		if received > maxLuaValue || bridge.bytes > 2*maxLuaValue {
			return nil, errors.New("plugin exceeded HTTP response limit")
		}
		if n > 0 {
			if err := state.CallByParam(lua.P{Fn: callback, Protect: true}, lua.LString(string(buffer[:n])), lua.LNumber(res.StatusCode)); err != nil {
				return nil, err
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, errors.New("plugin HTTP response ended prematurely")
		}
	}
	return response, nil
}

type boundedLuaReader struct {
	reader   io.Reader
	bridge   *luaHTTP
	received int
	limitErr error
}

func (r *boundedLuaReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.received += n
	r.bridge.bytes += n
	if r.received > maxLuaValue || r.bridge.bytes > 2*maxLuaValue {
		r.limitErr = errors.New("plugin exceeded HTTP response limit")
		return 0, r.limitErr
	}
	return n, err
}

func (bridge *luaHTTP) sse(values luaValues, input *lua.LTable, onEvent *lua.LFunction) (lua.LValue, error) {
	res, response, err := bridge.doRequest(values, input)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		text, err := bridge.readBody(res.Body)
		if err != nil {
			return nil, err
		}
		response.RawSetString("body", lua.LString(text))
		return response, nil
	}
	state := values.state
	bounded := &boundedLuaReader{reader: res.Body, bridge: bridge}
	var callbackErr error
	readErr := modelhttp.ReadSSELimit(bounded, maxLuaValue, func(event modelhttp.Event) bool {
		if event.Comment {
			return true
		}
		table := state.CreateTable(0, 2)
		table.RawSetString("event", lua.LString(event.Name))
		table.RawSetString("data", lua.LString(event.Data))
		if err := state.CallByParam(lua.P{Fn: onEvent, NRet: 1, Protect: true}, table, lua.LNumber(res.StatusCode)); err != nil {
			callbackErr = err
			return false
		}
		keep := state.Get(-1)
		state.Pop(1)
		return keep != lua.LFalse
	})
	if callbackErr != nil {
		return nil, callbackErr
	}
	if bounded.limitErr != nil {
		return nil, bounded.limitErr
	}
	if readErr != nil {
		if state.Context().Err() != nil {
			return nil, state.Context().Err()
		}
		if errors.Is(readErr, modelhttp.ErrSSELineLimit) || errors.Is(readErr, modelhttp.ErrSSEEventLimit) {
			return nil, errors.New("plugin exceeded HTTP response limit")
		}
		return nil, errors.New("plugin HTTP response ended prematurely")
	}
	return response, nil
}

func (bridge *luaHTTP) tail(values luaValues, input *lua.LTable, optsTable *lua.LTable) (lua.LValue, error) {
	params, address, err := bridge.decodeParams(values, input)
	if err != nil {
		return nil, err
	}
	limit := defaultLuaTailMax
	followRedirects := true
	stripAuth := true
	if optsTable != nil {
		var opts struct {
			Limit                  *int  `json:"limit"`
			FollowRedirects        *bool `json:"followRedirects"`
			StripAuthOnCrossOrigin *bool `json:"stripAuthOnCrossOrigin"`
		}
		if err := values.decode(optsTable, &opts); err != nil {
			return nil, err
		}
		if opts.Limit != nil {
			limit = *opts.Limit
		}
		if opts.FollowRedirects != nil {
			followRedirects = *opts.FollowRedirects
		}
		if opts.StripAuthOnCrossOrigin != nil {
			stripAuth = *opts.StripAuthOnCrossOrigin
		}
	}
	if limit <= 0 || limit > 1_000_000 {
		return nil, errors.New("invalid plugin log tail limit")
	}
	state := values.state
	initialOrigin := httpOrigin(address)
	credentialed := true
	for redirects := 0; ; redirects++ {
		req, err := http.NewRequestWithContext(state.Context(), params.Method, address.String(), strings.NewReader(params.Body))
		if err != nil {
			return nil, errors.New("invalid plugin HTTP request")
		}
		for key, value := range params.Headers {
			req.Header.Set(key, value)
		}
		if !credentialed {
			req.Header.Del("Authorization")
			req.Header.Del("Private-Token")
			req.Header.Del("Cookie")
		}
		res, err := bridge.client.Do(req)
		if err != nil {
			if state.Context().Err() != nil {
				return nil, state.Context().Err()
			}
			return nil, errors.New("plugin HTTP request failed")
		}
		if followRedirects && (res.StatusCode == 301 || res.StatusCode == 302 || res.StatusCode == 303 || res.StatusCode == 307 || res.StatusCode == 308) {
			location, locErr := res.Location()
			res.Body.Close()
			if locErr != nil || redirects >= 5 {
				return nil, errors.New("invalid or excessive plugin HTTP redirects")
			}
			if httpOrigin(location) == "" || (address.Scheme == "https" && location.Scheme != "https") {
				return nil, errors.New("unsafe plugin HTTP redirect")
			}
			if params.Method != http.MethodGet && params.Method != http.MethodHead && res.StatusCode != 307 && res.StatusCode != 308 {
				return nil, errors.New("plugin HTTP redirect does not preserve method")
			}
			if stripAuth && httpOrigin(location) != initialOrigin {
				credentialed = false
			}
			address = location
			continue
		}
		defer res.Body.Close()
		response := luaResponseTable(state, res)
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			text, tailErr := hostinghttp.Tail(res.Body, limit)
			if tailErr != nil {
				if state.Context().Err() != nil {
					return nil, state.Context().Err()
				}
				return nil, tailErr
			}
			response.RawSetString("body", lua.LString(text))
			return response, nil
		}
		data, readErr := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		if readErr != nil {
			if state.Context().Err() != nil {
				return nil, state.Context().Err()
			}
			return nil, errors.New("plugin HTTP response ended prematurely")
		}
		response.RawSetString("body", lua.LString(string(data)))
		return response, nil
	}
}

func (bridge *luaHTTP) lookupEnv(name string) (lua.LValue, error) {
	if name == "" || len(name) > 256 || strings.ContainsAny(name, "=\x00") {
		return nil, errors.New("invalid environment variable name")
	}
	var value string
	var ok bool
	if bridge.env != nil {
		value, ok = bridge.env[name]
	} else {
		value, ok = os.LookupEnv(name)
	}
	if !ok {
		return lua.LNil, nil
	}
	trimmed := textutil.Trim(value)
	if trimmed == "" {
		return lua.LNil, nil
	}
	return lua.LString(trimmed), nil
}

func (bridge *luaHTTP) exec(values luaValues, argvTable *lua.LTable, optsTable *lua.LTable) (lua.LValue, error) {
	bridge.execCalls++
	if bridge.execCalls > maxLuaExecCalls {
		return nil, errors.New("plugin exceeded command execution limit")
	}
	var argv []string
	if err := values.decode(argvTable, &argv); err != nil || len(argv) == 0 || len(argv) > 64 {
		return nil, errors.New("exec requires a non-empty argv array of at most 64 strings")
	}
	if argv[0] == "" {
		return nil, errors.New("exec program name cannot be empty")
	}
	for _, arg := range argv {
		if len(arg) > 4096 || strings.ContainsRune(arg, 0) {
			return nil, errors.New("invalid exec argument")
		}
	}
	timeout := 10 * time.Second
	var env map[string]string
	if optsTable != nil {
		var opts struct {
			TimeoutMs *int              `json:"timeoutMs"`
			Env       map[string]string `json:"env"`
		}
		if err := values.decode(optsTable, &opts); err != nil {
			return nil, err
		}
		if opts.TimeoutMs != nil {
			ms := min(max(*opts.TimeoutMs, 100), 30_000)
			timeout = time.Duration(ms) * time.Millisecond
		}
		if len(opts.Env) > 32 {
			return nil, errors.New("exec env has too many entries")
		}
		for key, value := range opts.Env {
			if key == "" || len(key) > 256 || strings.ContainsAny(key, "=\x00") || len(value) > 8192 || strings.ContainsRune(value, 0) {
				return nil, errors.New("invalid exec env entry")
			}
		}
		env = opts.Env
	}
	ctx := values.state.Context()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	run := bridge.run
	if run == nil {
		if _, err := exec.LookPath(argv[0]); err != nil {
			return lua.LNil, nil
		}
		run = process.Run
	}
	root := string(filepath.Separator)
	if cwd, err := os.Getwd(); err == nil {
		root = filepath.VolumeName(cwd) + string(filepath.Separator)
	}
	result := run(ctx, argv, process.RunOptions{
		Directory: root,
		Timeout:   timeout,
		ForThread: true,
		Env:       env,
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if result.ExitCode == 127 && result.Stdout == "" {
		return lua.LNil, nil
	}
	table := values.state.CreateTable(0, 3)
	table.RawSetString("exitCode", lua.LNumber(result.ExitCode))
	table.RawSetString("stdout", lua.LString(textutil.HeadUnits(result.Stdout, maxLuaExecStdout)))
	table.RawSetString("stderr", lua.LString(textutil.HeadUnits(result.Stderr, maxLuaExecStderr)))
	return table, nil
}
