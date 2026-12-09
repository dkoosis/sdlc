package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The parsers of outside data (bd and gh JSON, a git diff, a reviewer's answer,
// a session transcript) must never panic, whatever they are fed: make audit runs
// each of these.

func FuzzDecodeBeadsAndPRs(f *testing.F) {
	f.Add(`[{"id":"sdlc-1","title":"t","status":"open","issue_type":"task","labels":["a"],"created_at":"2026-01-01T00:00:00Z"}]`)
	f.Add(`[{"number":7,"title":"feat: x","state":"OPEN","statusCheckRollup":[{"name":"check","status":"IN_PROGRESS","startedAt":"2026-01-01T00:00:00Z"}],"files":[{"path":"a.go"}]}]`)
	f.Add(`{"reviewThreads":{"nodes":[{"path":"a.go","comments":{"nodes":[{"author":{"login":"x"},"body":"b"}]}}]}}`)
	f.Add(`null`)
	f.Add(`[{"id":1}]`)
	f.Fuzz(func(_ *testing.T, raw string) {
		var bs []bead
		_ = decode(raw, &bs)
		var ps []pr
		_ = decode(raw, &ps)
		var ts []thread
		_ = decode(raw, &ts)
	})
}

// FuzzChanged runs a fix's diff through the step that excuses lines
// (unextended) as well, with the fixed file's text: its hand-written
// scanners index lines a fix wrote, and one read past the start of a line
// cut to its own tail (sdlc's fix #873 to #851's widened check).
func FuzzChanged(f *testing.F) {
	f.Add("diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1,2 +1,3 @@\n a\n-b\n+c\n+d\n", "a\nc\nd\n")
	f.Add("--- /dev/null\n+++ b/new.go\n@@ -0,0 +1 @@\n+x\n", "x\n")
	f.Add("@@ -1 +1 @@\n-a\n+b\n", "b\n")
	f.Add("--- a/y.go\n+++ b/y.go\n@@ -3,3 +3,3 @@ package a\n func Y(\n-\troutine, rel, expect string,\n+\trel, expect string,\n ) {\n", "package a\n\nfunc Y(\n\trel, expect string,\n) {\n\tgo y()\n}\n")
	f.Add("--- a/x.go\n+++ b/x.go\n@@ -1 +1,4 @@\n-\treturn a && !moved(x)\n+\treturn a && !split(x) && !moved(x)\n+}\n+\n+func split(x string) bool {\n", "\treturn a && !split(x) && !moved(x)\n}\n\nfunc split(x string) bool {\n\treturn x == \"\"\n}\n")
	f.Add("--- a/x.go\n@@ -1 +-1 @@\n-a\n+b := a\n", "b := a\n")
	f.Add("@@", "")
	f.Add("", "")
	f.Fuzz(func(_ *testing.T, diff, fixed string) {
		changed(diff, nil)
		changed(diff, func(_, line string, _ int) bool { return line != "" && line[0] == '+' })
		changed(diff, unextended(diff, func(string) string { return fixed }, func(string) bool { return false }))
	})
}

func FuzzFindings(f *testing.F) {
	f.Add(`{"path":"cmd/x.go","line":2,"severity":"P2","title":"a wrong sum","body":"x"}`)
	f.Add(`{"findings":0}`)
	f.Add("{\"met\":true}\nnot json\n")
	f.Add("")
	f.Fuzz(func(_ *testing.T, answer string) {
		findings(answer)
	})
}

func FuzzReadTranscript(f *testing.F) {
	f.Add(`{"timestamp":"2026-01-01T00:00:00.000Z","type":"assistant","message":{"id":"m1","usage":{"input_tokens":1,"output_tokens":2},"content":[{"type":"tool_use","id":"t1","name":"AskUserQuestion","input":{"questions":[{"question":"q"}]}}]}}` + "\n")
	f.Add(`{"timestamp":"2026-01-01T00:00:01Z","type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"a"}]}}` + "\n")
	f.Add(`{"type":"attachment","attachment":"SessionStart ▶ Next build x\\n"}` + "\n")
	f.Add(`{"timestamp":"`)
	f.Add("")
	f.Fuzz(func(t *testing.T, content string) {
		p := filepath.Join(t.TempDir(), "t.jsonl")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, _ = readTranscript(p)
	})
}
