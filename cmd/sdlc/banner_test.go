package main

import (
	"strings"
	"testing"
)

// The strip shows how far the epic has come, and the styling never gets in
// the way: plain output has no escape codes, NO_COLOR keeps only bold.
func TestStrip(t *testing.T) {
	if got, want := strip(build, plain), "◼ Discover  ◼ Plan  ◼ Build  ◻ Test  ◻ Ship  ◻ Learn"; got != want {
		t.Errorf("plain strip\n got %q\nwant %q", got, want)
	}
	if got := strip(build, bold); strings.Contains(got, "38;5;") || !strings.Contains(got, "\033[1mBuild") {
		t.Errorf("bold strip should embolden only the current stage: %q", got)
	}
	if got := strip(build, color); !strings.Contains(got, "\033[38;5;179m◼ ") || !strings.Contains(got, "\033[38;5;108m◼ Plan") {
		t.Errorf("color strip should paint current gold and done sage: %q", got)
	}
}
