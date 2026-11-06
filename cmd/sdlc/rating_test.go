package main

import (
	"strings"
	"testing"
)

func TestRisk(t *testing.T) {
	rotating(t)
	s, _ := risk(`{"results":[{"score":0.351,"factors":{"reach":0.222},"degraded":false}]}`)
	p := pr{Number: 9, Title: "feat: x", Checks: []check{{State: "SUCCESS"}}, Files: []file{{Path: "x.go", Additions: 60}}}
	p.Score, p.Unscored = risk(`{"results":[{"score":null,"degraded":true,"note":"index is stale"}]}`)
	if got, _ := prNext([]pr{p}, nil); s == nil || *s != 0.351 || p.Score != nil || !strings.HasPrefix(got.do, "post the Claude review on #9") || !strings.Contains(got.why, "snipe could not score it (index is stale)") {
		t.Errorf("got %v %v, %q, %q", s, p.Score, got.do, got.why)
	}
}
