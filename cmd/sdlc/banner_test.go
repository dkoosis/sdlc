package main

import (
	"strings"
	"testing"
)

// The strip shows how far the epic has come, and the styling never gets in
// the way: plain output has no escape codes, NO_COLOR keeps only bold.
func TestStrip(t *testing.T) {
	if got, want := strip(build, plain), "▪ discover  ▪ plan  ▪ build  ▫ test  ▫ ship  ▫ learn"; got != want {
		t.Errorf("plain strip\n got %q\nwant %q", got, want)
	}
	if got := strip(build, bold); strings.Contains(got, "38;5;") || !strings.Contains(got, "\033[1mbuild") {
		t.Errorf("bold strip should embolden only the current stage: %q", got)
	}
	if got := strip(build, color); !strings.Contains(got, "\033[38;5;179m▪ ") || !strings.Contains(got, "\033[38;5;108m▪ plan") {
		t.Errorf("color strip should paint current gold and done sage: %q", got)
	}
}

// A long North Star wraps with each later line under its first word.
func TestWrap(t *testing.T) {
	got := wrap("sdloop keeps every session and agent pointed at dk's goal", 20, "  ")
	want := "sdloop keeps every\n  session and agent\n  pointed at dk's goal"
	if got != want {
		t.Errorf("wrap\n got %q\nwant %q", got, want)
	}
}
