package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/browser"
)

type testLane struct {
	bytes.Buffer
	deadline time.Time
}

func (*testLane) SetDeadline(time.Time) error { return nil }
func (l *testLane) SetWriteDeadline(t time.Time) error {
	l.deadline = t
	return nil
}

func TestMediaTicketLanes(t *testing.T) {
	const origin = "https://example.test"
	const id = "project/thread"
	ticket := strings.Repeat("a", ticketSize)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := &mediaSession{ctx: ctx, cancel: cancel, origin: origin, id: id, transport: "websocket", ready: make(chan struct{})}
	h := mediaHub{sessions: map[string]*mediaSession{ticket: s}}
	lane := func(name string) *testLane { l := new(testLane); l.WriteString(name + ticket); return l }
	if h.attach(lane("v"), origin, "websocket", "other", nil) != nil ||
		h.attach(lane("v"), "https://other.test", "websocket", id, nil) != nil ||
		h.attach(lane("v"), origin, "webtransport", "", nil) != nil ||
		h.attach(lane("x"), origin, "websocket", id, nil) != nil ||
		h.attach(lane("v"), origin, "websocket", id, &mediaSession{}) != nil {
		t.Fatal("invalid binding accepted")
	}
	if h.attach(lane("v"), origin, "websocket", id, nil) != s || h.attach(lane("v"), origin, "websocket", id, nil) != nil {
		t.Fatal("video must bind once")
	}
	select {
	case <-s.ready:
		t.Fatal("missing audio")
	default:
	}
	if h.attach(lane("a"), origin, "websocket", id, s) != s {
		t.Fatal("missing second lane")
	}
	select {
	case <-s.ready:
	default:
		t.Fatal("session did not start")
	}
	if h.attach(lane("a"), origin, "websocket", id, s) != nil {
		t.Fatal("replayed ticket")
	}
}

func TestMediaOfferLifecycle(t *testing.T) {
	api := new(API)
	defer api.media.close()
	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: addr.IP})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	addr.Port = udp.LocalAddr().(*net.UDPAddr).Port
	r := httptest.NewRequestWithContext(context.WithValue(t.Context(), http.LocalAddrContextKey, addr), "GET", "http://localhost/", nil)
	r.Header.Set("Origin", "http://localhost")
	cmd := browser.UserAction{Text: "webtransport"}
	if reply, stop := api.offerMedia(t.Context(), r, "id", cmd); stop != nil || reply["ticket"] != nil {
		t.Fatal("issued a ticket on unavailable UDP port")
	}
	cmd.Text = "websocket"
	reply, cancel := api.offerMedia(t.Context(), r, "id", cmd)
	if cancel == nil {
		t.Fatal("no websocket fallback")
	}
	cancel()
	lane := new(testLane)
	lane.WriteString("v" + reply["ticket"].(string))
	if api.media.attach(lane, "http://localhost", "websocket", "id", nil) != nil {
		t.Fatal("expired ticket accepted")
	}
}

func TestMediaRecord(t *testing.T) {
	l := new(testLane)
	if err := writeRecord(l, 'v', []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(l.Next(4)) != 4 || !bytes.Equal(l.Bytes(), []byte{'v', 1, 2, 3}) {
		t.Fatal("invalid frame envelope")
	}
}

func TestWebSocketLargeFrameDeadline(t *testing.T) {
	l := new(testLane)
	start := time.Now()
	if err := writeRecord(l, 'v', make([]byte, 4<<20)); err != nil {
		t.Fatal(err)
	}
	if l.deadline.Before(start.Add(12*time.Second)) || l.deadline.After(time.Now().Add(13*time.Second)) {
		t.Fatalf("unexpected large frame budget: %v", l.deadline.Sub(start))
	}
}

func TestMediaEndpointReopensAfterIdle(t *testing.T) {
	api := new(API)
	defer api.media.close()
	tcp, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	addr := tcp.Addr().(*net.TCPAddr)
	r := httptest.NewRequestWithContext(context.WithValue(t.Context(), http.LocalAddrContextKey, addr), "GET", "http://localhost/", nil)
	r.Header.Set("Origin", "http://localhost")
	var previous string
	for range 2 {
		reply, stop := api.offerMedia(t.Context(), r, "id", browser.UserAction{Text: "webtransport"})
		if stop == nil {
			t.Fatal("failed to bind UDP endpoint")
		}
		pin, _ := reply["pin"].(string)
		if pin == previous || len(pin) != 44 || reply["port"] != addr.Port {
			t.Fatal("invalid certificate or endpoint")
		}
		previous = pin
		api.media.retire()
		stop()
		deadline := time.Now().Add(2 * time.Second)
		for {
			api.media.mu.Lock()
			pending := len(api.media.sessions)
			api.media.mu.Unlock()
			if pending == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("stale ticket")
			}
			time.Sleep(time.Millisecond)
		}
		api.media.retire()
	}
}
