package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// N17: a policy change staged with the content it would catch is accepted.
// A commit that weakens the allowlist AND adds content the old policy would
// have caught must fail the gate.

func TestN17_StagedAllowlistWeakensAttribution(t *testing.T) {
	dir := repo(t)
	mail := "who" + "@" + "corp.io"

	// Establish a HEAD commit with a restrictive allowlist.
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\nrelease/allowlist.txt\n")
	writeFile(t, filepath.Join(dir, "THIRD_PARTY.md"), "| go.mod | module paths |\n")
	gitIn(t, "add", ".")
	gitIn(t, "commit", "-q", "-m", "initial")

	// Stage a weakened allowlist that adds go.mod as an attribution path,
	// AND stage go.mod content that the old policy would have caught.
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\nrelease/allowlist.txt\n[attribution]\ngo.mod\n")
	writeFile(t, filepath.Join(dir, "go.mod"), "module x\n// by "+mail+"\n")
	gitIn(t, "add", ".")

	// The staged allowlist exempts go.mod from email checks, so the scan
	// passes. This is the bug: the policy change and the content it covers
	// arrived together, and the gate should fail.
	rc, out, _ := do("--tree")
	if rc != 1 {
		t.Errorf("N17 staged policy change with covered content: want exit 1, got %d\n%s", rc, out)
	}
}

func TestN17_StagedAllowlistWeakensOwner(t *testing.T) {
	dir := repo(t)

	// Establish a HEAD commit with a restrictive allowlist.
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\nrelease/allowlist.txt\n")
	writeFile(t, filepath.Join(dir, "ok.md"), "fine\n")
	gitIn(t, "add", ".")
	gitIn(t, "commit", "-q", "-m", "initial")

	// Add an owner-marked term to the deny list for this test.
	owner := "owner" + "person"
	denyPath := filepath.Join(t.TempDir(), "deny.txt")
	writeFile(t, denyPath, "owner:"+owner+"\n")
	t.Setenv("CROSSLENS_DENYLIST", denyPath)

	// Stage a weakened allowlist that adds LICENSE as an owner path,
	// AND stage LICENSE content with the owner-marked term.
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\nrelease/allowlist.txt\n[owner]\nLICENSE\n")
	writeFile(t, filepath.Join(dir, "LICENSE"), owner+"\n")
	gitIn(t, "add", ".")

	rc, out, _ := do("--tree")
	if rc != 1 {
		t.Errorf("N17 staged owner policy change with covered content: want exit 1, got %d\n%s", rc, out)
	}
}

func TestN17_LegitimatePolicyChangePasses(t *testing.T) {
	dir := repo(t)

	// Establish a HEAD commit with a restrictive allowlist.
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\nrelease/allowlist.txt\n")
	writeFile(t, filepath.Join(dir, "go.mod"), "module x\n// by who@example.com\n")
	writeFile(t, filepath.Join(dir, "THIRD_PARTY.md"), "| go.mod | module paths |\n")
	// go.mod already exists with an email that's in the email-allow list.
	gitIn(t, "add", ".")
	gitIn(t, "commit", "-q", "-m", "initial")

	// Stage only a policy change (adding go.mod as attribution). No new
	// content is added, so this is a legitimate cleanup.
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\nrelease/allowlist.txt\n[attribution]\ngo.mod\n")
	gitIn(t, "add", "release/allowlist.txt")
	// go.mod is NOT modified and has an email-allow'd address.

	rc, out, _ := do("--tree")
	if rc != 0 {
		t.Errorf("N17 legitimate policy change without new content: want exit 0, got %d\n%s", rc, out)
	}
}

func TestN17_UnchangedAllowlistUsesOnlyStagedPolicy(t *testing.T) {
	dir := repo(t)
	mail := "who" + "@" + "corp.io"

	// Establish HEAD with the same allowlist that will be staged.
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\nrelease/allowlist.txt\n[attribution]\ngo.mod\n")
	writeFile(t, filepath.Join(dir, "THIRD_PARTY.md"), "| go.mod | module paths |\n")
	gitIn(t, "add", ".")
	gitIn(t, "commit", "-q", "-m", "initial")

	// Stage new content at the attribution path. The allowlist is unchanged
	// from HEAD, so the exemption was already in place.
	writeFile(t, filepath.Join(dir, "go.mod"), "module x\n// by "+mail+"\n")
	gitIn(t, "add", "go.mod")

	rc, out, _ := do("--tree")
	// The exemption was already in HEAD, so the new email is legitimately exempt.
	if rc != 0 {
		t.Errorf("N17 unchanged allowlist with new content at existing attribution path: want exit 0, got %d\n%s", rc, out)
	}
}

func TestN17_AttributionPathAlreadyExistsInHead(t *testing.T) {
	dir := repo(t)
	mail := "who" + "@" + "corp.io"

	// HEAD already has go.mod as an attribution path AND go.mod with an email.
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\nrelease/allowlist.txt\n[attribution]\ngo.mod\n")
	writeFile(t, filepath.Join(dir, "go.mod"), "module x\n// by "+mail+"\n")
	writeFile(t, filepath.Join(dir, "THIRD_PARTY.md"), "| go.mod | module paths |\n")
	gitIn(t, "add", ".")
	gitIn(t, "commit", "-q", "-m", "initial")

	// Stage an allowlist that adds another attribution path. The go.mod
	// exemption was already in HEAD, so it's not new.
	writeFile(t, filepath.Join(dir, "release/allowlist.txt"), "[tree]\nrelease/allowlist.txt\n[attribution]\ngo.mod\ngo.sum\n")
	// Also add go.sum with an email. go.mod was already exempt, go.sum is
	// a NEW exemption being added alongside new content at that path.
	writeFile(t, filepath.Join(dir, "go.sum"), "// signed by "+mail+"\n")
	writeFile(t, filepath.Join(dir, "THIRD_PARTY.md"), "| go.mod | module paths |\n| go.sum | checksums |\n")
	gitIn(t, "add", ".")

	rc, out, _ := do("--tree")
	// go.sum is a new attribution path that didn't exist in HEAD.
	// The staged content at go.sum has an email. This should fail.
	if rc != 1 {
		t.Errorf("N17 new attribution path go.sum with covered content: want exit 1, got %d\n%s", rc, out)
	}
	// The go.mod email should still be exempt (it was already in HEAD).
	if strings.Contains(out, "go.mod") && strings.Contains(out, "email") {
		t.Errorf("N17 existing attribution path go.mod should not be flagged:\n%s", out)
	}
}
