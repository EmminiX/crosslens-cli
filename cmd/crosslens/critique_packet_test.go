package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/converge"
	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
	state "github.com/EmminiX/crosslens-cli/internal/run"
	"github.com/EmminiX/crosslens-cli/internal/schema"
	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

// TestCritiquePacket tests the critique packet functionality as specified in the design.
func TestCritiquePacket(t *testing.T) {
	t.Run("worklist_matches", func(t *testing.T) {
		run := critRun(t, "T2")
		rc, out, _ := do("reread", "--run", run, "--json")
		if rc != 0 {
			t.Fatalf("reread: %d %s", rc, out)
		}
		rr := jsonOf(t, out)
		wantList, wantMatches := rr["reread"].([]any), rr["proposed_matches"].([]any)
		pktFile := filepath.Join(t.TempDir(), "packet.json")
		if rc, o, e := do("packet", "--run", run, "--critique", "--out", pktFile); rc != 0 {
			t.Fatalf("packet --critique: %d %s %s", rc, o, e)
		}
		b, _ := os.ReadFile(pktFile)
		pkt := jsonOf(t, string(b))
		gotList := pkt["worklist"].([]any)
		if len(gotList) != len(wantList) || len(gotList) == 0 {
			t.Fatalf("worklist len %d, want %d", len(gotList), len(wantList))
		}
		for i := range gotList {
			g, w := gotList[i].(map[string]any), wantList[i].(map[string]any)
			if g["id"] != w["finding"] || g["pass"] != w["pass"] {
				t.Errorf("entry %d mismatch: got %v, want %v", i, g, w)
			}
		}
		if len(pkt["proposed_matches"].([]any)) != len(wantMatches) {
			t.Errorf("matches len mismatch")
		}
	})

	t.Run("shape_submits", func(t *testing.T) {
		run := critRun(t, "T2")
		pktFile := filepath.Join(t.TempDir(), "packet.json")
		if rc, o, e := do("packet", "--run", run, "--critique", "--out", pktFile); rc != 0 {
			t.Fatalf("packet --critique: %d %s %s", rc, o, e)
		}
		b, _ := os.ReadFile(pktFile)
		shape, ok := jsonOf(t, string(b))["critique_file_shape"].(map[string]any)
		if !ok || shape["schema"] != "crosslens.critique/1" || shape["run"] != run {
			t.Fatalf("invalid shape: %v", shape)
		}
		assessments, ok := shape["assessments"].([]any)
		if !ok || len(assessments) < 2 {
			t.Fatalf("expected at least 2 assessments in shape, got %d", len(assessments))
		}

		ra := receiptOf(t, run, "A-0001")
		rc, outS, _ := do("search", "--run", run, "--finding", "A-0001", "--pattern", "models.get", "--pattern", "return record")
		if rc != 0 {
			t.Fatalf("search: %d %s", rc, outS)
		}
		rs, rb := jsonOf(t, outS)["receipt"].(string), receiptOf(t, run, "B-0001")

		a0, a1 := assessments[0].(map[string]any), assessments[1].(map[string]any)
		a0["decision"], a0["reason"], a0["receipts"] = "keep", "verified via window & search", []any{ra, rs}
		a1["decision"], a1["merge_into"], a1["reason"], a1["receipts"] = "merge", "A-0001", "same defect", []any{rb}

		// Naked assessments array fails submit
		nakedBytes, _ := json.Marshal([]any{a0, a1})
		nakedFile := filepath.Join(t.TempDir(), "naked.json")
		os.WriteFile(nakedFile, nakedBytes, 0600)
		rcN, outN, _ := do("submit", "--run", run, "--critique", nakedFile)
		if rcN != exitValidation || !strings.Contains(outN, "schema") {
			t.Fatalf("naked submit: %d %s", rcN, outN)
		}

		// Full generated critique document succeeds on first submit
		critBytes, _ := json.Marshal(shape)
		critFile := filepath.Join(t.TempDir(), "critique.json")
		os.WriteFile(critFile, critBytes, 0600)
		if rcSub, outSub, e := do("submit", "--run", run, "--critique", critFile); rcSub != 0 || !strings.Contains(outSub, "accepted") {
			t.Fatalf("submit critique: %d %s %s", rcSub, outSub, e)
		}
	})

	t.Run("empty_worklist", func(t *testing.T) {
		m := &state.Manifest{Run: "r1", Tier: "T2", Passes: []string{"A"}, Snapshot: snapshot.Snapshot{Digest: "d1", Commit: "c1"}}
		d := runData{findings: []pass.StoredFinding{}, assess: []converge.Assessment{}}
		list, matches := rereadList(d)
		pktBytes, err := buildCritiquePacket(m, d, list, matches)
		if err != nil {
			t.Fatal(err)
		}
		pkt := jsonOf(t, string(pktBytes))
		if len(pkt["worklist"].([]any)) != 0 || len(pkt["critique_file_shape"].(map[string]any)["assessments"].([]any)) != 0 {
			t.Errorf("expected empty worklist and assessments")
		}
	})

	t.Run("assessed_ids", func(t *testing.T) {
		run := critRun(t, "T2")
		ra := receiptOf(t, run, "A-0001")
		good := critiqueFile(t, run, assessment("A-0001", "keep", []string{ra}, nil))
		if rc, o, e := do("submit", "--run", run, "--critique", good); rc != 0 {
			t.Fatalf("submit A-0001: %d %s %s", rc, o, e)
		}

		pktFile := filepath.Join(t.TempDir(), "packet.json")
		if rc, o, e := do("packet", "--run", run, "--critique", "--out", pktFile); rc != 0 {
			t.Fatalf("packet --critique: %d %s %s", rc, o, e)
		}
		b, _ := os.ReadFile(pktFile)
		pkt := jsonOf(t, string(b))

		for _, entry := range pkt["worklist"].([]any) {
			e := entry.(map[string]any)
			if e["id"] == "A-0001" && e["assessed"] != true {
				t.Errorf("A-0001 assessed = %v, want true", e["assessed"])
			}
			if e["id"] == "B-0001" && e["assessed"] != false {
				t.Errorf("B-0001 assessed = %v, want false", e["assessed"])
			}
		}

		shape := pkt["critique_file_shape"].(map[string]any)
		assessments := shape["assessments"].([]any)
		if len(assessments) != 1 || assessments[0].(map[string]any)["finding"] != "B-0001" {
			t.Fatalf("expected only B-0001 in shape, got %v", assessments)
		}
	})

	t.Run("batch_limits", func(t *testing.T) {
		run := critRun(t, "T2")
		pktFile := filepath.Join(t.TempDir(), "packet.json")
		if rc, _, _ := do("packet", "--run", run, "--critique", "--out", pktFile); rc != 0 {
			t.Fatalf("packet --critique failed")
		}
		b, _ := os.ReadFile(pktFile)
		limits := jsonOf(t, string(b))["limits"].(map[string]any)
		if limits["max_assessments"].(float64) != 500 || limits["file"] != "5 MiB" {
			t.Errorf("unexpected limits: %v", limits)
		}

		// Size refusal: packet exceeding 5 MiB is refused before writing, leaving no file
		dir, _ := state.StateDir()
		r, _ := state.Open(dir, run)
		r.Update("test", func(tx *state.Tx) error {
			var sp pass.StoredPass
			readJSON(tx, passFile("A"), &sp)
			sp.Findings[0].Claim = string(bytes.Repeat([]byte("X"), schema.MaxEnvelopeBytes))
			return writeJSON(tx, passFile("A"), sp)
		})

		outPath := filepath.Join(t.TempDir(), "oversized.json")
		rc, out, _ := do("packet", "--run", run, "--critique", "--out", outPath)
		if rc != exitLimit || !strings.Contains(out, "size-limit") {
			t.Errorf("oversized: %d %s, want exitLimit with size-limit", rc, out)
		}
		if _, err := os.Stat(outPath); !os.IsNotExist(err) {
			t.Errorf("output file %s was created despite size refusal", outPath)
		}
		if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(outPath), ".crosslens-critique-packet-*")); len(matches) > 0 {
			t.Errorf("temporary file left: %v", matches)
		}
	})

	t.Run("t0_and_open_and_converged", func(t *testing.T) {
		outPath := filepath.Join(t.TempDir(), "x.json")
		rc, out, _ := do("packet", "--run", critRun(t, "T0"), "--critique", "--out", outPath)
		wantRefusal(t, rc, out, exitState, "t0-no-critique")

		repo, _ := mkrepo(t, subFiles)
		_, prepOut, _ := do("prepare", repo, "--ref", "HEAD", "--tier", "T2")
		rc, out, _ = do("packet", "--run", strings.TrimSpace(prepOut), "--critique", "--out", outPath)
		wantRefusal(t, rc, out, exitState, "peer-open")

		run := critRun(t, "T2")
		good := critiqueFile(t, run, assessment("B-0001", "merge", []string{receiptOf(t, run, "B-0001")}, obj{"merge_into": "A-0001"}), assessment("A-0001", "keep", []string{receiptOf(t, run, "A-0001")}, nil))
		do("submit", "--run", run, "--critique", good)
		do("converge", "--run", run)
		rc, out, _ = do("packet", "--run", run, "--critique", "--out", outPath)
		wantRefusal(t, rc, out, exitState, "run-converged")
	})

	t.Run("both_selectors", func(t *testing.T) {
		run, outPath := critRun(t, "T2"), filepath.Join(t.TempDir(), "x.json")
		for _, args := range [][]string{
			{"packet", "--run", run, "--pass", "A", "--critique", "--out", outPath},
			{"packet", "--run", run, "--critique"},
			{"packet", "--critique", "--out", outPath},
		} {
			if rc, _, _ := do(args...); rc != exitUsage {
				t.Errorf("%v: exit %d, want exitUsage", args, rc)
			}
		}
	})

	t.Run("target_and_symlink_refusal", func(t *testing.T) {
		run := critRun(t, "T2")
		tmp := t.TempDir()
		target, link := filepath.Join(tmp, "target.json"), filepath.Join(tmp, "link.json")
		os.WriteFile(target, []byte("{}"), 0600)
		os.Symlink(target, link)
		rc, out, _ := do("packet", "--run", run, "--critique", "--out", link)
		wantRefusal(t, rc, out, exitInput, "out-is-link")

		_, o0, _ := do("status", "--run", run, "--json")
		st := jsonOf(t, o0)
		rc, out, _ = do("packet", "--run", run, "--critique", "--out", filepath.Join(st["state_dir"].(string), "p.json"))
		wantRefusal(t, rc, out, exitInput, "inside-run-dir")

		repo := st["manifest"].(map[string]any)["repo"].(string)
		rc, out, _ = do("packet", "--run", run, "--critique", "--out", filepath.Join(repo, "p.json"))
		wantRefusal(t, rc, out, exitInput, "inside-target")
	})

	t.Run("redaction", func(t *testing.T) {
		run := critRun(t, "T2")
		dir, _ := state.StateDir()
		r, _ := state.Open(dir, run)

		// Plant a token-shaped claim in pass A; pass B remains clean
		r.Update("test", func(tx *state.Tx) error {
			var sp pass.StoredPass
			if err := readJSON(tx, passFile("A"), &sp); err != nil {
				return err
			}
			sp.Findings[0].Claim = "token secret " + subJWT + " leaked"
			return writeJSON(tx, passFile("A"), sp)
		})

		pktFile := filepath.Join(t.TempDir(), "packet.json")
		if rc, o, e := do("packet", "--run", run, "--critique", "--out", pktFile); rc != 0 {
			t.Fatalf("packet --critique failed: %d %s %s", rc, o, e)
		}
		b, _ := os.ReadFile(pktFile)

		var canaries map[string]string
		r.View(func(tx *state.Tx) error { return readJSON(tx, canariesFile, &canaries) })
		for pn, canary := range canaries {
			if canary != "" && bytes.Contains(b, []byte(canary)) {
				t.Errorf("packet leaks canary for %s", pn)
			}
		}
		if bytes.Contains(b, []byte(subJWT)) || bytes.Contains(b, []byte("ANALYTICS_KEY")) {
			t.Error("packet leaks raw secret or source text")
		}

		pkt := jsonOf(t, string(b))
		for _, entry := range pkt["worklist"].([]any) {
			e := entry.(map[string]any)
			if e["id"] == "A-0001" {
				claim := e["claim"].(string)
				if strings.Contains(claim, subJWT) || !strings.Contains(claim, "{REDACTED-jwt}") {
					t.Errorf("planted token-shaped claim not masked: %q", claim)
				}
			}
			if e["id"] == "B-0001" {
				claim := e["claim"].(string)
				if claim != "UNIQUE-CLAIM-B" {
					t.Errorf("clean claim changed: %q, want UNIQUE-CLAIM-B", claim)
				}
			}
		}
	})
}

// A learned value inside an ordinary-looking path is spliced into the packet after KnownLeaks.
func TestCritiquePacketRefusesLearnedSecretInOrdinaryPath(t *testing.T) {
	const pw = "learnedsecretvalue"
	path := "docs/" + pw + ".md"
	if !ordinaryName(path) {
		t.Fatal("fixture path must look ordinary")
	}
	sc := &redact.Scrubber{}
	sc.Learn("https://user:" + pw + "@example.test/db")
	if !sc.KnownLeaks(path) {
		t.Fatal("fixture: path does not hold the learned value")
	}
	m := &state.Manifest{Run: "r1", Tier: "T2", Passes: []string{"A"}, Snapshot: snapshot.Snapshot{
		Digest: "d1", Commit: "c1", Selected: []snapshot.File{{Path: path, Size: 1, SHA256: strings.Repeat("ab", 32)}},
	}}
	d := runData{findings: []pass.StoredFinding{}, assess: []converge.Assessment{}}
	list, matches := rereadList(d)
	pkt, err := buildCritiquePacket(m, d, list, matches, sc)
	if err == nil || strings.Contains(string(pkt), pw) {
		t.Fatalf("packet kept a learned secret in a path: err=%v bytes=%q", err, pkt)
	}
}
