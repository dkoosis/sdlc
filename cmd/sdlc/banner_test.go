package main

import (
	"strings"
	"testing"
)

// The North Star is shown whole, wrapped under its first word; plain output
// has no escape codes and NO_COLOR keeps only bold.
func TestBanner(t *testing.T) {
	star := "sdloop keeps every session and agent pointed at dk's goal"
	e := &epicView{id: "e-1", title: "Ship it", stage: "build", closed: 2, total: 5, handoff: "handoff: built it"}
	got := banner(star, e, "start x", plain, 24)
	want := "▌ ★ sdloop keeps every\n    session and agent\n    pointed at dk's goal\n\n◼ Ship it (2/5) e-1\n  ▪ discover  ▪ plan  ▪ build  ▫ test  ▫ ship  ▫ learn\n  handoff: built it\n\n▶ Next: start x\n"
	if got != want {
		t.Errorf("plain banner\n got %q\nwant %q", got, want)
	}
	if got := banner(star, e, "start x", bold, 80); strings.Contains(got, "38;5;") || !strings.Contains(got, "\033[1mNext:") {
		t.Errorf("bold banner should only embolden: %q", got)
	}
	if got := banner(star, e, "start x", color, 80); !strings.Contains(got, "\033[38;5;179m▶") || !strings.Contains(got, "\033[38;5;108m▪ plan") || !strings.Contains(got, "\033[38;5;179m▪ \033[0m\033[1mbuild") {
		t.Errorf("color banner should paint the marks gold: %q", got)
	}
}
