package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The pages the scenarios' mnemd answers with, as the real mnemd page-lines
// prints them for acmeIndex and twinIndex, a %s for the page's path.
const (
	acmeIndex = "---\nid: abc123abc123\n---\n# Acme\n★ Acme ships its draft\n\n## Now\n- **Next** (2026-11-10): send Acme the draft\n"
	acmeLines = `{"id":"abc123abc123","path":"%s","star":{"text":"Acme ships its draft"},"next":{"date":"2026-11-10","text":"send Acme the draft"}}`
	twinIndex = "---\nid: def456def456\n---\n# App\n★ the app twin star\n"
	twinLines = `{"id":"def456def456","path":"%s","star":{"text":"the app twin star"}}`
)

// The scenarios' fake mnemd answers page-lines as the real one does: a
// folder two below a page gets that page, a repo with a twin folder gets
// the twin's, and a folder with no page at or above it, up to the vault
// root, gets {}. CI installs no mnemd, so there it is skipped.
func TestPageLinesContract(t *testing.T) {
	mnemd, err := exec.LookPath("mnemd")
	if err != nil {
		t.Skip("no mnemd on PATH: CI does not install it")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	vault, code := dir+"/vault", dir+"/code"
	acme, twin := vault+"/projects/acme/_index.md", vault+"/projects/acme/app/_index.md"
	deep, repo, bare := vault+"/projects/acme/notes/deep", code+"/acme/app", vault+"/elsewhere"
	for _, d := range []string{deep, repo, bare, filepath.Dir(twin)} {
		must(t, os.MkdirAll(d, 0o755))
	}
	must(t, os.WriteFile(acme, []byte(acmeIndex), 0o644))
	must(t, os.WriteFile(twin, []byte(twinIndex), 0o644))
	gitIn(t, repo, "init", "-q")
	for _, c := range []struct{ folder, want string }{
		{deep, fmt.Sprintf(acmeLines, acme)},
		{repo, fmt.Sprintf(twinLines, twin)},
		{bare, "{}"},
	} {
		cmd := exec.Command(mnemd, "page-lines", "--", c.folder)
		cmd.Env = append(os.Environ(), "MNEMD_NUGBASE="+vault, "MNEMD_PROJECTS="+code)
		out, err := cmd.Output()
		var got, want subject
		if err == nil {
			err = json.Unmarshal(out, &got)
		}
		must(t, json.Unmarshal([]byte(c.want), &want))
		if err != nil || got != want {
			t.Errorf("mnemd page-lines %s = %v %s, want the fake's %s", c.folder, err, out, c.want)
		}
	}
}
