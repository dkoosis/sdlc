package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// cubicQuota records an empty key as unknown, and every request after
// initialize names the protocol version the server agreed to.
func TestCubicQuota(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "headers")
	fake := map[string]string{
		"keyring": `printf "$KEY"`,
		// the request's headers come on stdin; each call's are logged after a ---
		"curl": `{ echo ---; cat; } >> "$LOG"
case "$*" in
*initialize\"*) printf 'HTTP/1.1 200 OK\r\nMcp-Session-Id: s1\r\n\r\n{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}' ;;
*get_subscription*) printf 'HTTP/1.1 200 OK\r\n\r\n{"result":{"structuredContent":{"plan":"pro","status":"active","reviewUsage":{"used":1,"limit":10}}}}' ;;
*) printf 'HTTP/1.1 202 Accepted\r\n\r\n' ;;
esac`,
	}
	for name, script := range fake {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("LOG", log)

	t.Setenv("KEY", "")
	if q := cubicQuota(context.Background(), time.Now()); q.state != "unknown" || !strings.Contains(q.why, "empty") {
		t.Errorf("empty key: got %s, %q", q.state, q.why)
	}

	t.Setenv("KEY", "k")
	if q := cubicQuota(context.Background(), time.Now()); q.state != "usable" {
		t.Errorf("a live key: got %s, %q", q.state, q.why)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(string(raw), "---\n")[1:]
	if len(calls) != 3 || strings.Contains(calls[0], "MCP-Protocol-Version") {
		t.Fatalf("got %d calls, or initialize sent a version: %q", len(calls), calls)
	}
	for _, c := range calls[1:] {
		if !strings.Contains(c, "MCP-Protocol-Version: 2025-06-18") {
			t.Errorf("a call after initialize has no MCP-Protocol-Version: %q", c)
		}
	}
}
