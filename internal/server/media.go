package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	wt "github.com/quic-go/webtransport-go"
	"io"
	"maps"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/daidr/Ariadne/internal/browser"
)

// A ticket is issued on the authorized control socket, scoped to that watch,
// and redeemed once per lane. Neither tickets nor bearer tokens go in URLs.
const ticketSize = 32

type mediaHub struct {
	mu        sync.Mutex
	closed    bool
	idle      *time.Timer
	sessions  map[string]*mediaSession
	listeners map[string]*mediaListener
}
type mediaPipe interface {
	io.ReadWriter
	SetDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}
type mediaSession struct {
	session               *wt.Session
	ctx                   context.Context
	cancel                context.CancelFunc
	origin, transport, id string
	video, audio          mediaPipe
	ready                 chan struct{}
}

func (h *mediaHub) close() {
	h.mu.Lock()
	h.closed = true
	if h.idle != nil {
		h.idle.Stop()
	}
	for _, s := range h.sessions {
		s.cancel()
	}
	listeners := maps.Clone(h.listeners)
	h.mu.Unlock()
	for _, l := range listeners {
		l.close()
	}
}

func (api *API) offerMedia(ctx context.Context, r *http.Request, id string, cmd browser.UserAction) (object, context.CancelFunc) {
	h := &api.media
	h.mu.Lock()
	defer h.mu.Unlock()
	reply := object{"name": "mediaOffer", "tabId": cmd.TabID, "request": cmd.Request, "transport": cmd.Text}
	if h.closed || (cmd.Text != "webtransport" && cmd.Text != "websocket") {
		return reply, nil
	}
	if cmd.Text == "webtransport" {
		pin, port, err := h.endpoint(r)
		if err != nil {
			return reply, nil
		}
		reply["pin"], reply["port"] = pin, port
	}
	var nonce [24]byte
	rand.Read(nonce[:])
	ticket := base64.RawURLEncoding.EncodeToString(nonce[:])
	life, cancel := context.WithCancel(ctx)
	s := &mediaSession{ctx: life, cancel: cancel, origin: r.Header.Get("Origin"), transport: cmd.Text, id: id, ready: make(chan struct{})}
	if h.sessions == nil {
		h.sessions = make(map[string]*mediaSession)
	}
	h.sessions[ticket] = s
	reply["ticket"] = ticket
	go func() {
		defer h.remove(ticket)
		defer cancel()
		select {
		case <-life.Done():
			return
		case <-time.After(6 * time.Second):
			return
		case <-s.ready:
		}
		s.relay(api.options.Browser, cmd)
	}()
	return reply, cancel
}

func (h *mediaHub) remove(ticket string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[ticket]
	delete(h.sessions, ticket)
	if !h.closed && s.transport == "webtransport" {
		// Let the peer receive the close and allow quick resubscriptions.
		if h.idle != nil {
			h.idle.Stop()
		}
		h.idle = time.AfterFunc(10*time.Second, h.retire)
	}
}

func (h *mediaHub) retire() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	for _, other := range h.sessions {
		if other.transport == "webtransport" {
			h.mu.Unlock()
			return
		}
	}
	listeners := h.listeners
	h.listeners = nil
	for _, l := range listeners {
		_ = l.socket.Close()
	}
	h.mu.Unlock()
	for _, l := range listeners {
		_ = l.server.Close()
	}
}

func (h *mediaHub) attach(pipe mediaPipe, origin, transport, id string, expected *mediaSession, connection ...*wt.Session) *mediaSession {
	var header [ticketSize + 1]byte
	_ = pipe.SetDeadline(time.Now().Add(4 * time.Second))
	if _, err := io.ReadFull(pipe, header[:]); err != nil {
		return nil
	}
	_ = pipe.SetDeadline(time.Time{})
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[string(header[1:])]
	if s == nil || s.ctx.Err() != nil || s.transport != transport || s.origin != origin || (id != "" && s.id != id) || (expected != nil && s != expected) {
		return nil
	}
	switch {
	case header[0] == 'v' && s.video == nil:
		s.video = pipe
	case header[0] == 'a' && s.audio == nil:
		s.audio = pipe
	default:
		return nil
	}
	if len(connection) > 0 {
		s.session = connection[0]
	}
	if s.video != nil && s.audio != nil {
		close(s.ready)
	}
	return s
}

func (h *mediaHub) socket(ctx context.Context, conn *websocket.Conn, origin, id string) {
	pipe := websocket.NetConn(ctx, conn, websocket.MessageBinary)
	conn.SetReadLimit(ticketSize + 1)
	s := h.attach(pipe, origin, "websocket", id, nil)
	if s == nil {
		return
	}
	select {
	case <-s.ctx.Done():
	case <-ctx.Done():
		s.cancel()
	}
}

// The same bounded length-prefixed records are used over HTTP/3 streams and
// binary WebSockets. Only a four-byte frame acknowledgement travels upstream.
func writeRecord(pipe mediaWriter, kind byte, data []byte) error {
	packet := make([]byte, 5+len(data))
	binary.BigEndian.PutUint32(packet, uint32(len(data)+1))
	packet[4] = kind
	copy(packet[5:], data)
	timeout := 4 * time.Second
	if _, ok := pipe.(*wt.SendStream); ok {
		timeout = 500 * time.Millisecond
	} else if kind == 'v' {
		// Match the capture watchdog's transfer allowance for large PNGs.
		timeout = min(30*time.Second, timeout+time.Duration(len(data)/512)*time.Millisecond)
	}
	_ = pipe.SetWriteDeadline(time.Now().Add(timeout))
	_, err := pipe.Write(packet)
	return err
}

type mediaWriter interface {
	io.Writer
	SetWriteDeadline(time.Time) error
}

type videoUpdate struct {
	header, data []byte
	independent  bool
	seq          uint32
}

func (s *mediaSession) relay(pages *browser.Pages, cmd browser.UserAction) {
	video := make(chan videoUpdate, 8)
	audio := make(chan []byte, 8)
	acks := make(chan uint32, 12)
	var sent atomic.Uint32
	var update videoUpdate
	pipe := browser.DirectMedia{StillDeltas: cmd.Delta, Reliable: s.transport == "websocket", FPS: cmd.FPS, Codecs: cmd.Codecs, Acks: acks, Stop: s.cancel, Packet: func(kind byte, data []byte) bool {
		switch kind {
		case 'a':
			select {
			case audio <- data:
			default:
			}
		case 'h':
			var m struct {
				Seq         uint32
				Independent bool
			}
			if json.Unmarshal(data, &m) != nil || m.Seq != update.seq+1 {
				return false
			}
			update = videoUpdate{header: data, seq: m.Seq, independent: m.Independent}
		case 'v':
			update.data = data
			select {
			case video <- update:
			case <-s.ctx.Done():
				return false
			}
		default:
			return false
		}
		return true
	}}
	info, err := pages.StartDirect(s.ctx, s.id, cmd.TabID, cmd.Local, pipe)
	if err != nil {
		return
	}
	meta, _ := json.Marshal(info)
	if writeRecord(s.video, 's', meta) != nil {
		return
	}
	go func() {
		defer s.cancel()
		var ack [4]byte
		var last uint32
		for {
			if _, e := io.ReadFull(s.video, ack[:]); e != nil {
				return
			}
			seq := binary.BigEndian.Uint32(ack[:])
			if seq <= last || seq > sent.Load() {
				return
			}
			last = seq
			select {
			case acks <- seq:
			case <-s.ctx.Done():
				return
			}
		}
	}()
	go func() {
		defer s.cancel()
		for {
			select {
			case <-s.ctx.Done():
				return
			case packet := <-audio:
				if writeRecord(s.audio, 'a', packet) != nil {
					return
				}
			}
		}
	}()
	// Each QUIC group starts with an independent reference. A blocked group
	// can be reset without tearing down the audio or control streams.
	var group *wt.SendStream
	defer func() {
		if group != nil {
			group.CancelWrite(0)
		}
	}()
	for {
		select {
		case <-s.ctx.Done():
			return
		case frame := <-video:
			var out mediaWriter = s.video
			if s.session != nil {
				if frame.independent {
					if group != nil {
						_ = group.Close()
					}
					group, err = s.session.OpenUniStreamSync(s.ctx)
					if err != nil {
						return
					}
				}
				if group == nil {
					continue
				}
				out = group
			}
			sent.Store(frame.seq)
			if writeRecord(out, 'h', frame.header) != nil || writeRecord(out, 'v', frame.data) != nil {
				if group == nil {
					return
				}
				group.CancelWrite(1)
				group = nil
			}
		}
	}
}
