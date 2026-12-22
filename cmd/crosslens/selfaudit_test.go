package main

import (
	"encoding/base64"
	"strings"
	"testing"
)

// auditRun makes a T1 run over subFiles plus extra, with pass A sealed, so a finding exists to ask
// windows and searches for. The coverage lists every file the capture selected.
func auditRun(t *testing.T, extra map[string]string) string {
	t.Helper()
	files := map[string]string{}
	for p, c := range subFiles {
		files[p] = c
	}
	for p, c := range extra {
		files[p] = c
	}
	repo, _ := mkrepo(t, files)
	rc, out, e := do("prepare", repo, "--ref", "HEAD", "--tier", "T1")
	if rc != 0 {
		t.Fatalf("prepare: %d %s %s", rc, out, e)
	}
	run := strings.TrimSpace(out)
	rc, out, e = do("preview", "--run", run, "--json")
	if rc != 0 {
		t.Fatalf("preview: %d %s %s", rc, out, e)
	}
	var cov []any
	for _, f := range jsonOf(t, out)["selected"].([]any) {
		cov = append(cov, obj{"path": f.(obj)["path"], "state": "read", "reason": nil})
	}
	env := subEnvelope(t, run, "A", "a.json", func(m map[string]any) { m["coverage"] = cov })
	if rc, o, e := do("submit", "--run", run, "--pass", "A", env); rc != 0 {
		t.Fatalf("submit: %d %s %s", rc, o, e)
	}
	return run
}

func windowOf(run, path string) (int, string) {
	rc, out, _ := do("window", "--run", run, "--finding", "A-0001", "--path", path, "--lines", "1-1")
	return rc, out
}

// A secret name spelled with a Cyrillic or Greek lookalike is the same secret to a
// reader. The Cyrillic e below is U+0435, written as an escape so the source stays plain.
func TestWindowRefusesConfusableSecretName(t *testing.T) {
	run := auditRun(t, map[string]string{
		".\u0435nv":        "LOOKALIKE_TOKEN=leak_leak_leak\n",
		"keys/id_rs\u0430": "synthetic key material\n",
		"docs/\u0435nv.md": "ordinary Unicode name\n",
	})
	for _, p := range []string{".\u0435nv", "keys/id_rs\u0430"} {
		if rc, out := windowOf(run, p); rc != 9 || strings.Contains(out, "leak_leak_leak") || strings.Contains(out, "synthetic key") {
			t.Errorf("window %q: exit %d, out %q", p, rc, out)
		}
	}
	if rc, out := windowOf(run, "docs/\u0435nv.md"); rc != 0 || !strings.Contains(out, "ordinary Unicode name") {
		t.Errorf("an ordinary Unicode name was refused: exit %d, out %q", rc, out)
	}
}

// The modern Docker credential store is a built-in secret path, not only the legacy
// .dockercfg. An unrelated config.json stays selectable.
func TestWindowRefusesDockerConfig(t *testing.T) {
	auth := base64.StdEncoding.EncodeToString([]byte("fixture:sample"))
	run := auditRun(t, map[string]string{
		".docker/config.json": `{"auths":{"synthetic.invalid":{"auth":"` + auth + `"}}}` + "\n",
		"app/config.json":     `{"theme":"dark"}` + "\n",
	})
	if rc, out := windowOf(run, ".docker/config.json"); rc != 9 || strings.Contains(out, strings.TrimRight(auth, "=")) {
		t.Errorf("window .docker/config.json: exit %d, out %q", rc, out)
	}
	if rc, out := windowOf(run, "app/config.json"); rc != 0 || !strings.Contains(out, "theme") {
		t.Errorf("an ordinary config.json was refused: exit %d, out %q", rc, out)
	}
}

// A scope that shares eight characters with a learned secret is refused like a
// pattern, before anything is counted or a receipt is stored.
func TestSearchRefusesSecretScope(t *testing.T) {
	run := auditRun(t, nil)
	rc, out, _ := do("search", "--run", run, "--finding", "A-0001", "--pattern", "hello", "--scope", subJWT[:8])
	if rc != 3 || strings.Contains(out, subJWT[:8]) || !strings.Contains(out, "scope-overlaps-secret") {
		t.Errorf("search with a secret scope: exit %d, out %q", rc, out)
	}
	if rc, out, _ := do("search", "--run", run, "--finding", "A-0001", "--pattern", "hello", "--scope", "README"); rc != 0 {
		t.Errorf("a path-prefix scope was refused: exit %d, out %q", rc, out)
	}
}
