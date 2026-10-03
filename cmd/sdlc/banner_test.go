package main

import (
	"strings"
	"testing"
)

// The North Star is shown whole, wrapped under its first word; the next
// step has its stage, why and alignment question; plain output has no
// escape codes and NO_COLOR keeps only bold.
func TestBanner(t *testing.T) {
	star := "sdlc keeps every session and agent pointed at dk's goal"
	e := &epicView{id: "e-1", title: "Ship it", stage: "build", closed: 2, total: 5, handoff: "handoff: built it"}
	v := view{star: star, epic: e, work: work{branch: "main"}, next: step{stage: "build", do: "write x", why: "it is ready", skill: "task", ask: "still aligned?"}}
	got := banner(v, plain, 24)
	want := "▌ ★ sdlc keeps every\n▌   session and agent\n▌   pointed at dk's goal\n\n◼ Ship it (2/5) e-1\n  ▪ discover  ▪ plan  ▪ build  ▫ test  ▫ ship  ▫ learn\n  handoff: built it\n\n▶ Next (build): write x · /sdlc:task\n  why: it is ready\n  ask: still aligned?\n"
	if got != want {
		t.Errorf("plain banner\n got %q\nwant %q", got, want)
	}
	if got := banner(v, bold, 80); strings.Contains(got, "38;5;") || !strings.Contains(got, "\033[1mNext (build):") {
		t.Errorf("bold banner should only embolden: %q", got)
	}
	if got := banner(v, color, 80); !strings.Contains(got, "\033[38;5;179m▶") || !strings.Contains(got, "\033[38;5;108m▪ plan") || !strings.Contains(got, "\033[38;5;179m▪ \033[1mbuild") {
		t.Errorf("color banner should paint the marks gold: %q", got)
	}
}

// With no epic open, the banner shows the closed epic with the last handoff,
// and the handoff whole, its own next included.
func TestBannerLastHandoff(t *testing.T) {
	v := view{star: "s", work: work{branch: "main"}, last: &epicView{id: "e-1", title: "Ship it", handoff: "handoff: shipped. next: dk names the goal"}, next: step{stage: "discover", do: "dk names the next epic's goal", why: "no epic is open"}}
	want := "▌ ★ s\n\n◻ Ship it (closed) e-1\n  handoff: shipped. next: dk names the goal\n\n▶ Next (discover): dk names the next epic's goal\n  why: no epic is open\n"
	if got := banner(v, plain, 80); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}
