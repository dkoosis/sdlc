package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// keepAwake starts caffeinate -i -w <this pid> and its func stops it
// (sdlc-ofv7). A fake caffeinate stands in so this runs under -short and on
// Linux; TestScenarioSweepKeepsMacAwake is its contract test against the real
// one, read through pmset on a Mac (sdlc-v2y3.13).
func TestKeepAwake(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "args")
	script := "#!/bin/sh\necho \"$$ $*\" > " + record + ".tmp && mv " + record + ".tmp " + record + "\nexec sleep 60\n"
	must(t, os.WriteFile(filepath.Join(dir, "caffeinate"), []byte(script), 0o755))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	stop := keepAwake(context.Background())
	var got []byte
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(record); err == nil {
			got = b
			break
		}
		if time.Now().After(deadline) {
			stop()
			t.Fatal("keepAwake started no caffeinate")
		}
	}
	pid, args, _ := strings.Cut(strings.TrimSpace(string(got)), " ")
	n, err := strconv.Atoi(pid)
	must(t, err)
	t.Cleanup(func() { _ = syscall.Kill(n, syscall.SIGKILL) })
	if want := fmt.Sprintf("-i -w %d", os.Getpid()); args != want {
		t.Errorf("caffeinate args %q, want %q", args, want)
	}
	stop()
	if err := syscall.Kill(n, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("caffeinate %d still runs after keepAwake's func returned: %v", n, err)
	}
}
