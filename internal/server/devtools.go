package server

import (
	"context"
	_ "embed"
	"mime"
	"net/http"
	"path"
	"time"

	"github.com/coder/websocket"
	"github.com/daidr/Ariadne/internal/domainerr"
)

//go:embed devtools.js
var devToolsHost []byte

func (api *API) devToolsAssets(w http.ResponseWriter, r *http.Request) error {
	id, _, err := api.browserAccess(r.Context(), r)
	if err != nil {
		return err
	}
	name := r.PathValue("asset")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Cache-Control", "no-store")
	switch name {
	case "":
		if !api.auth.ValidBearerHeader(r.Header) {
			return domainerr.NotFound(r.URL.Path)
		}
		http.SetCookie(w, api.auth.DevToolsCookie(r))
		w.WriteHeader(http.StatusNoContent)
		return nil
	case "ariadne.js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, err = w.Write(devToolsHost)
		return err
	case "panel.html":
		// Only the parent view supplies the authenticated socket and starts the
		// module. A direct visit has no access to a debugging session.
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; worker-src 'self' blob:; connect-src 'self' data: blob:; object-src 'none'; frame-ancestors 'self'; base-uri 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, err = w.Write([]byte(`<!doctype html><html><head><meta charset="utf-8"><title>DevTools</title><link rel="stylesheet" href="application_tokens.css"><link rel="stylesheet" href="design_system_tokens.css"></head><body></body></html>`))
		return err
	}
	data, err := api.options.Browser.DevToolsAsset(r.Context(), id, name)
	if err != nil {
		return domainerr.NotFound(r.URL.Path)
	}
	typ := mime.TypeByExtension(path.Ext(name))
	if path.Ext(name) == ".js" {
		typ = "text/javascript; charset=utf-8"
	}
	if typ == "" {
		typ = "application/octet-stream"
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, err = w.Write(data)
	return err
}

func (api *API) debugBrowser(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	id, allowed, err := api.browserAccess(ctx, r)
	if err != nil {
		return err
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"ariadne.browser"}})
	if err != nil {
		return nil
	}
	defer conn.CloseNow()
	conn.SetReadLimit(8 << 20)
	inspector, err := api.options.Browser.Inspect(ctx, id, r.PathValue("tabId"))
	if err != nil {
		return nil
	}
	defer inspector.Close()
	go func() {
		defer cancel()
		for {
			kind, data, err := conn.Read(ctx)
			if err != nil || kind != websocket.MessageText || inspector.Send(ctx, data) != nil {
				return
			}
		}
	}()
	check := time.NewTicker(5 * time.Second)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-inspector.Done():
			return nil
		case <-check.C:
			if !allowed() {
				return nil
			}
		case msg := <-inspector.Messages():
			write, stop := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Write(write, websocket.MessageText, []byte(msg))
			stop()
			if err != nil {
				return nil
			}
		}
	}
}
