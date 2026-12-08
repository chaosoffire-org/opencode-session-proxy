package proxy

import (
	"bufio"
	"bytes"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/resolve"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestProxyWebSocketUpgrade(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "expected websocket", http.StatusBadRequest)
			return
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "hijack unsupported", http.StatusInternalServerError)
			return
		}
		conn, readWriter, err := hijacker.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := readWriter.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n"); err != nil {
			return
		}
		if err := readWriter.Flush(); err != nil {
			return
		}
		line, err := readWriter.ReadString('\n')
		if err != nil {
			return
		}
		if _, err := readWriter.WriteString("echo:" + line); err != nil {
			return
		}
		_ = readWriter.Flush()
	}))
	t.Cleanup(upstream.Close)

	logs := &syncBuffer{}
	handler := New(testConfig(t, upstream.URL, resolve.ModeAuto), Options{
		Logger: slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo})),
	})
	proxyServer := httptest.NewServer(handler)
	t.Cleanup(proxyServer.Close)

	conn, err := net.Dial("tcp", strings.TrimPrefix(proxyServer.URL, "http://"))
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}

	_, err = fmt.Fprintf(conn, "GET /v1/chat/completions HTTP/1.1\r\n"+
		"Host: proxy\r\n"+
		"Connection: Upgrade\r\n"+
		"Upgrade: websocket\r\n"+
		"Sec-WebSocket-Version: 13\r\n"+
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"+
		"\r\n")
	if err != nil {
		t.Fatalf("write upgrade request: %v", err)
	}

	reader := bufio.NewReader(conn)
	tp := textproto.NewReader(reader)
	statusLine, err := tp.ReadLine()
	if err != nil {
		t.Fatalf("read status line: %v", err)
	}
	if !strings.Contains(statusLine, "101") {
		t.Fatalf("status line = %q, want 101", statusLine)
	}
	headers, err := tp.ReadMIMEHeader()
	if err != nil {
		t.Fatalf("read response headers: %v", err)
	}
	if got := headers.Get("Upgrade"); !strings.EqualFold(got, "websocket") {
		t.Fatalf("Upgrade = %q", got)
	}

	if _, err := fmt.Fprint(conn, "hello\n"); err != nil {
		t.Fatalf("write tunnel data: %v", err)
	}
	line, err := tp.ReadLine()
	if err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if line != "echo:hello" {
		t.Fatalf("echo = %q, want echo:hello", line)
	}

	_ = conn.Close()

	deadline := time.Now().Add(3 * time.Second)
	for {
		entries := logEntries(t, logs.String())
		for _, entry := range entries {
			if entry["msg"] != "request" {
				continue
			}
			if got := entry["status"]; got != float64(http.StatusSwitchingProtocols) {
				t.Fatalf("logged status = %v, want 101", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("request was not logged after the tunnel closed:\n%s", logs.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
