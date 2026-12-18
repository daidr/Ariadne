package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/config"
	"github.com/daidr/Ariadne/internal/process"
	"github.com/daidr/Ariadne/internal/service"
)

type startupProgress struct {
	bytes.Buffer
	ready atomic.Bool
}

func (p *startupProgress) Write(data []byte) (int, error) {
	p.ready.Store(true)
	return p.Buffer.Write(data)
}

func TestStartupDuringDatabaseMigration(t *testing.T) {
	home := t.TempDir()
	ledger := process.NewLedger()
	defer ledger.Close()
	if left, err := ledger.Open(t.Context(), filepath.Join(home, "processes.json")); err != nil || left.OwnerAlive {
		t.Fatal(left, err)
	}
	var stdout startupProgress
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !stdout.ready.Load() || r.URL.Path != "/api/service/status" || r.Header.Get("Authorization") != "Bearer test" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, `{"pid":%d}`, os.Getpid())
	}))
	defer server.Close()
	addr := server.Listener.Addr().(*net.TCPAddr)
	cfg := config.Config{Home: home, Host: addr.IP.String(), Port: addr.Port, Token: "test"}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	// A stale journal for the PID being replaced must not extend the wait.
	if _, err := waitForStartup(ctx, cfg, os.Getpid(), time.Millisecond, &stdout); err == nil || stdout.Len() != 0 {
		t.Fatalf("waited for the old PID: %v %q", err, stdout.String())
	}
	// Only start answering once the grace period has expired. Holding the
	// journal alone is enough to wait, never enough to report ready.
	snap, err := waitForStartup(ctx, cfg, 0, time.Millisecond, &stdout)
	if err != nil || snap.PID != os.Getpid() || !strings.Contains(stdout.String(), "still starting") {
		t.Fatalf("startup = %+v, %v, output %q", snap, err, stdout.String())
	}
}

func TestDetachedBindFailureReachesServiceLog(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	home := t.TempDir()
	logPath := service.LogPath(home)
	err = cmdServe(t.Context(), []string{
		"--home", home, "--host", "127.0.0.1", "--port", strconv.Itoa(listener.Addr().(*net.TCPAddr).Port),
		"--managed-by", service.ManagedWindowsRun, "--log-file", logPath,
	}, io.Discard, io.Discard)
	if err == nil {
		t.Fatal("expected bind failure")
	}
	data, readErr := os.ReadFile(logPath)
	if readErr != nil || !bytes.Contains(data, []byte(err.Error())) {
		t.Fatalf("service log = %q, %v, want %v", data, readErr, err)
	}
}
