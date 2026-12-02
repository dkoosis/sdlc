package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// machineBuilders is the most builders that run at once on this machine,
// across every repo's sweep and sdlc health's tournaments: review, not the
// machine, is the limit (sdlc-6z12).
const machineBuilders = 5

// errNoSlot is why no builder starts while every slot is held.
var errNoSlot = fmt.Errorf("all %d builder slots on this machine are held, by other sweeps or sdlc health", machineBuilders)

// slotDir holds one lock file for each builder slot.
func slotDir() string { return filepath.Join(stateDir(), "builders") }

// takeSlot holds the first free builder slot until the file it returns is
// closed. The kernel frees it when the process exits, a crash too. It is
// flock, not fcntl as holdSweep's: a process's own fcntl locks never
// conflict, so one sweep would take a slot it already holds.
func takeSlot() (*os.File, error) {
	if err := os.MkdirAll(slotDir(), 0o755); err != nil {
		return nil, err
	}
	for n := 1; n <= machineBuilders; n++ {
		f, err := os.OpenFile(filepath.Join(slotDir(), "slot-"+strconv.Itoa(n)+".lock"), os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			return nil, err
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		_ = f.Close()
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, err
		}
	}
	return nil, errNoSlot
}

// waitSlot is takeSlot, waiting for a slot to free until ctx ends.
func waitSlot(ctx context.Context) (*os.File, error) {
	for {
		f, err := takeSlot()
		if !errors.Is(err, errNoSlot) {
			return f, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(time.Second): // often, so a sweep between its builders' steps does not win each freed slot
		}
	}
}
