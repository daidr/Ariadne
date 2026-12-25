package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	wt "github.com/quic-go/webtransport-go"
)

type mediaListener struct {
	socket  *net.UDPConn
	server  *wt.Server
	cert    atomic.Pointer[tls.Certificate]
	pin     string
	expires time.Time
}

func (l *mediaListener) close() {
	_ = l.server.Close()
	_ = l.socket.Close()
}

// WebTransport certificate hashes require short-lived ECDSA certificates.
// Rotate in memory without replacing the listener or disturbing active streams.
func (l *mediaListener) renew(ip net.IP) error {
	now := time.Now()
	if now.Add(time.Hour).Before(l.expires) {
		return nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(12 * 24 * time.Hour),
		IPAddresses: []net.IP{ip}, DNSNames: []string{"localhost"},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return err
	}
	l.cert.Store(&tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key})
	sum := sha256.Sum256(der)
	l.pin = base64.StdEncoding.EncodeToString(sum[:])
	l.expires = tmpl.NotAfter
	return nil
}

// Only bind the local address reached by the authenticated TCP connection.
// If UDP is unavailable, the caller can use the existing WebSocket endpoint.
func (h *mediaHub) endpoint(r *http.Request) (string, int, error) {
	addr, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok || addr.IP.IsUnspecified() || r.Header.Get("Origin") == "" {
		return "", 0, errors.New("missing media address")
	}
	key := addr.String()
	if l := h.listeners[key]; l != nil {
		if err := l.renew(addr.IP); err != nil {
			return "", 0, err
		}
		return l.pin, addr.Port, nil
	}
	l := new(mediaListener)
	if err := l.renew(addr.IP); err != nil {
		return "", 0, err
	}
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: addr.IP, Zone: addr.Zone, Port: addr.Port})
	if err != nil {
		return "", 0, err
	}
	l.socket = udp
	l.server = &wt.Server{
		H3: &http3.Server{
			TLSConfig:      &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{http3.NextProtoH3}, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return l.cert.Load(), nil }},
			QUICConfig:     &quic.Config{MaxIdleTimeout: 20 * time.Second, MaxIncomingStreams: 8, MaxIncomingUniStreams: 8},
			MaxHeaderBytes: 8192,
		},
		CheckOrigin: func(req *http.Request) bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			for _, s := range h.sessions {
				if s.origin == req.Header.Get("Origin") && s.transport == "webtransport" && s.ctx.Err() == nil && s.video == nil {
					return true
				}
			}
			return false
		},
	}
	l.server.H3.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/browser-media" || req.Method != http.MethodConnect {
			http.NotFound(w, req)
			return
		}
		session, e := l.server.Upgrade(w, req)
		if e != nil {
			return
		}
		defer session.CloseWithError(0, "")
		limit, cancel := context.WithTimeout(session.Context(), 5*time.Second)
		defer cancel()
		var pending *mediaSession
		for range 2 {
			stream, err := session.AcceptStream(limit)
			if err != nil {
				return
			}
			s := h.attach(stream, req.Header.Get("Origin"), "webtransport", "", pending, session)
			if s == nil {
				return
			}
			if pending == nil {
				defer s.cancel()
			}
			pending = s
		}
		select {
		case <-pending.ctx.Done():
		case <-session.Context().Done():
		}
	})
	if h.listeners == nil {
		h.listeners = make(map[string]*mediaListener)
	}
	h.listeners[key] = l
	go func() {
		_ = l.server.Serve(udp)
		h.mu.Lock()
		if h.listeners[key] == l {
			delete(h.listeners, key)
		}
		h.mu.Unlock()
		_ = udp.Close()
	}()
	return l.pin, addr.Port, nil
}
