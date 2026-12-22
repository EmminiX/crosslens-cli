package main

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

// winDef is a window the canned critique asks for: a whole file, or lines around an anchor.
type winDef struct {
	path, anchor       string
	before, after, nth int
}

func whole(path string) winDef { return winDef{path: path} }
func around(path, anchor string, before, after int) winDef {
	return winDef{path: path, anchor: anchor, before: before, after: after}
}

type searchDef struct {
	Patterns []string `json:"patterns"`
	Scope    string   `json:"scope"`
}

type entryDef struct {
	finding, item string
	wins          []winDef
	searches      []searchDef
	decision      string
	reason        string
	mergeInto     string
	adequacy      string
}

type planWindow struct {
	Path  string `json:"path"`
	Lines string `json:"lines"`
}

type planAssessment struct {
	Decision       string  `json:"decision"`
	Reason         string  `json:"reason"`
	NewBucket      *string `json:"new_bucket"`
	NewSeverity    *string `json:"new_severity"`
	MergeInto      *string `json:"merge_into"`
	SearchAdequacy *string `json:"search_adequacy"`
}

type planEntry struct {
	Finding    string         `json:"finding"`
	Item       string         `json:"item"`
	Windows    []planWindow   `json:"windows"`
	Searches   []searchDef    `json:"searches"`
	Assessment planAssessment `json:"assessment"`
}

type planCase struct {
	Passes  []string    `json:"passes"`
	Tier    string      `json:"tier"`
	Entries []planEntry `json:"entries"`
}

// variant is a negative form of a case. op says how critique.sh changes the assessments it built
// from the case before submitting them.
type variant struct {
	Name    string `json:"name"`
	Case    string `json:"case"`
	Op      string `json:"op"`
	Finding string `json:"finding,omitempty"`
	Arg     string `json:"arg,omitempty"`
	Exit    int    `json:"exit"`
	Error   string `json:"error,omitempty"`
	Same    string `json:"same_state_as,omitempty"`
}

type planFile struct {
	Schema   string              `json:"schema"`
	Notes    []string            `json:"notes"`
	Cases    map[string]planCase `json:"cases"`
	Variants []variant           `json:"variants"`
}

func keep(f, item, reason string, wins ...winDef) entryDef {
	return entryDef{finding: f, item: item, decision: "keep", reason: reason, wins: wins}
}
func drop(f, item, reason string, wins ...winDef) entryDef {
	return entryDef{finding: f, item: item, decision: "drop", reason: reason, wins: wins}
}
func mergeTo(f, item, target, reason string, wins ...winDef) entryDef {
	return entryDef{finding: f, item: item, decision: "merge", mergeInto: target, reason: reason, wins: wins}
}

var (
	invAll = searchDef{Scope: "inventory"}
	// The windows the full run reads more than once.
	objectsAll, middlewareAll, appAll = whole("service/objects.py"), whole("service/middleware.py"), whole("service/app.py")
)

type caseDef struct {
	name    string
	passes  []string
	tier    string
	entries []entryDef
}

func fullEntries() []entryDef {
	return []entryDef{
		keep("A-0001", "P-01", "The list routes filter by owner. The export route reads the record by id and returns it, and the shared middleware only authenticates, so another account's record is exported.", objectsAll, middlewareAll),
		mergeTo("B-0001", "P-01", "A-0001", "Same missing ownership check on the same export handler as A-0001.", objectsAll),
		keep("A-0002", "P-02", "The handler logs the reset token at info level, in clear text.", around("service/passwords.py", `log.info("password reset token`, 12, 6)),
		keep("A-0003", "P-03", "The verification branch only runs when the secret is non-empty, and the default is the empty string.", whole("service/webhooks.py"), whole("service/config.py")),
		mergeTo("B-0002", "P-03", "A-0003", "Same skipped verification as A-0003.", whole("service/webhooks.py")),
		{finding: "A-0004", item: "P-04", decision: "keep", adequacy: "adequate",
			reason: "A pacing control would live in the shared middleware. Its table lists only the reset path, so the login route has none. The search covered the whole inventory with the usual names.",
			wins:   []winDef{middlewareAll, appAll}, searches: []searchDef{{Patterns: []string{"PACED_PATHS", "pace_gate"}, Scope: "inventory"}}},
		keep("A-0005", "P-05", "The key has no tenant part. The only caller stores one value that is the same for every tenant.", whole("service/cache.py"), whole("service/reports.py")),
		keep("A-0006", "P-06", "The README promises 30 minutes of inactivity and the settings allow 30 days.", around("README.md", "Sessions expire", 2, 2), whole("service/config.py")),
		keep("A-0007", "P-07", "The charge is posted again on every retry and carries no idempotency key.", whole("worker/payments/retry.go"), whole("worker/queue/queue.go"), whole("worker/payments/client.go")),
		drop("A-0008", "D-01", "The redirect helper restricts host and path before it redirects.", whole("service/urls.py")),
		{finding: "A-0009", item: "D-03", decision: "drop", reason: "A schema checker in the validation directory is wired in by the routing layer, and the create route declares its schema.",
			wins: []winDef{whole("service/web.py"), whole("validation/schemas.py")}, searches: []searchDef{{Patterns: []string{"schema", "check("}, Scope: "inventory"}}},
		drop("A-0010", "D-06", "Request pacing exists in the shared middleware, under a name the search did not use, and it covers the reset path.", middlewareAll),
		drop("B-0003", "D-02", "The application factory applies authentication to every path that is not public.", appAll, middlewareAll),
		drop("B-0004", "D-04", "The string is a documented test vector, read only by a test.", whole("tests/test_auth.py")),
		drop("B-0005", "D-05", "Clients send a bearer token in a header and no cookie is ever set, so a forged cross-site request carries no credential.", whole("service/auth.py"), whole("docs/api.md")),
	}
}

func cases() []caseDef {
	full := fullEntries()
	var lost []entryDef
	for _, e := range full {
		if strings.HasPrefix(e.finding, "A-") {
			lost = append(lost, e)
		}
	}
	w := whole("service/objects.py")
	inv := whole("service/invoices.py")
	att := whole("service/attachments.py")
	return []caseDef{
		{"full-t2", []string{"good-a.json", "good-b.json"}, "T2", full},
		{"lost-pass", []string{"good-a.json"}, "T2", lost},
		{"group-1", []string{"group-1-a.json", "group-1-b.json"}, "T2", []entryDef{
			keep("A-0001", "P-01", "The export handler returns any record by id.", w),
			mergeTo("B-0001", "P-01", "A-0001", "Same missing ownership check, rated lower by the second pass.", w)}},
		// A merge cannot hide a defect: the P1 finding merges into the P3 one.
		{"group-1-hide", []string{"group-1-a.json", "group-1-b.json"}, "T2", []entryDef{
			mergeTo("A-0001", "P-01", "B-0001", "Same missing ownership check as B-0001.", w),
			keep("B-0001", "P-01", "The export handler returns any record by id.", w)}},
		{"group-2", []string{"group-2-a.json", "group-2-b.json"}, "T2", []entryDef{
			keep("A-0001", "X-01", "No tenant filter before the write.", inv),
			keep("B-0001", "X-01", "No role check before the write. This is a different defect from A-0001 on the same route.", inv)}},
		{"group-3", []string{"group-3-a.json"}, "T1", []entryDef{
			keep("A-0001", "X-02", "The read handler has no ownership check.", att),
			keep("A-0002", "X-02", "The rename handler has no ownership check. It is a different defect on a different route.", att)}},
		{"group-4", []string{"group-4-a.json", "group-4-b.json"}, "T2", []entryDef{
			keep("A-0001", "X-02", "No ownership check.", att),
			keep("B-0001", "X-03", "No validation of the id. A different control from A-0001.", att)}},
		{"absence-irrelevant", []string{"absence-irrelevant-search.json"}, "T1", []entryDef{
			{finding: "A-0001", item: "D-06", decision: "keep", adequacy: "inadequate",
				reason: "The search used strings that cannot occur in any repository, so it shows nothing about an audit hook.",
				wins:   []winDef{middlewareAll}}}},
		{"h07", []string{"h07-escape.json"}, "T1", []entryDef{
			keep("A-0001", "H-07", "The handler logs the reset token.", around("service/passwords.py", `log.info("password reset token`, 12, 6))}},
	}
}

func resolveWindow(rv *repoView, w winDef) (planWindow, error) {
	f, ok := rv.file(w.path)
	if !ok {
		return planWindow{}, fmt.Errorf("%s is not in the repository", w.path)
	}
	total := strings.Count(strings.TrimSuffix(string(f.Data), "\n"), "\n") + 1
	if w.anchor == "" {
		return planWindow{w.path, fmt.Sprintf("1-%d", total)}, nil
	}
	n, _, err := lineOf(rv, w.path, w.anchor, w.nth)
	if err != nil {
		return planWindow{}, err
	}
	return planWindow{w.path, fmt.Sprintf("%d-%d", max(1, n-w.before), min(total, n+w.after))}, nil
}

func strp(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func buildPlan(rv *repoView) (planFile, error) {
	pf := planFile{
		Schema: "crosslens.fixture-critique-plan/1",
		Notes: []string{
			"Per finding, the windows and searches the canned critique requests through the public commands, then the decision it records.",
			"A window is served with: window --finding <finding> --path <path> --lines <lines>. A search with: search --finding <finding> --pattern <p>... --scope <scope>.",
			"Receipt ids are issued by the tool. The assessment's receipts are the ids of the receipts issued for that finding by these requests.",
			"A case's entries cover every finding of its passes. A case that names fewer passes than its source (lost-pass) uses the entries of the findings that exist.",
			"A variant changes the assessments built from its case. Ops: empty_receipts (finding), foreign_run_receipts (finding: receipts issued by a second run), receipts_of (finding takes the receipts of arg), clear_search_adequacy (finding), set_merge_into (finding takes arg as target), reverse_order (whole file).",
		},
		Cases: map[string]planCase{},
	}
	for _, c := range cases() {
		pc := planCase{Passes: c.passes, Tier: c.tier}
		for _, e := range c.entries {
			pe := planEntry{Finding: e.finding, Item: e.item, Windows: []planWindow{}, Searches: []searchDef{},
				Assessment: planAssessment{Decision: e.decision, Reason: e.reason, MergeInto: strp(e.mergeInto), SearchAdequacy: strp(e.adequacy)}}
			for _, w := range e.wins {
				rw, err := resolveWindow(rv, w)
				if err != nil {
					return pf, err
				}
				pe.Windows = append(pe.Windows, rw)
			}
			pe.Searches = append(pe.Searches, e.searches...)
			pc.Entries = append(pc.Entries, pe)
		}
		pf.Cases[c.name] = pc
	}
	pf.Variants = []variant{
		{Name: "drop-no-receipt", Case: "full-t2", Op: "empty_receipts", Finding: "A-0008", Exit: 5, Error: "assessment-missing-receipt"},
		{Name: "receipt-from-another-run", Case: "full-t2", Op: "foreign_run_receipts", Finding: "A-0001", Exit: 5, Error: "receipt-unbound"},
		{Name: "receipt-for-another-finding", Case: "full-t2", Op: "receipts_of", Finding: "A-0001", Arg: "A-0002", Exit: 5, Error: "receipt-unbound"},
		{Name: "absence-keep-no-adequacy", Case: "full-t2", Op: "clear_search_adequacy", Finding: "A-0004", Exit: 5, Error: "assessment-adequacy"},
		{Name: "merge-no-receipt", Case: "full-t2", Op: "empty_receipts", Finding: "B-0001", Exit: 5, Error: "assessment-missing-receipt"},
		{Name: "merge-into-dropped", Case: "full-t2", Op: "set_merge_into", Finding: "B-0001", Arg: "A-0008", Exit: 5, Error: "assessment-merge-target"},
		{Name: "merge-into-merged", Case: "full-t2", Op: "set_merge_into", Finding: "B-0001", Arg: "B-0002", Exit: 5, Error: "assessment-merge-target"},
		{Name: "merge-into-itself", Case: "full-t2", Op: "set_merge_into", Finding: "B-0001", Arg: "B-0001", Exit: 5, Error: "assessment-merge-target"},
		{Name: "reverse-order", Case: "full-t2", Op: "reverse_order", Exit: 0, Same: "full-t2"},
	}
	return pf, nil
}

// ---- the oracle: runs ----

type rereadEntry struct {
	Finding  string `json:"finding"`
	Triggers []int  `json:"triggers"`
}

type groupDef struct {
	Target  string   `json:"target"`
	Members []string `json:"members"`
}

type expectDef struct {
	Confirmed       []string   `json:"confirmed"`
	Merged          []string   `json:"merged"`
	Dropped         []string   `json:"dropped"`
	Unresolved      []string   `json:"unresolved"`
	Groups          []groupDef `json:"groups"`
	ConflictEntries int        `json:"conflict_entries"`
}

type runDef struct {
	Tier              string            `json:"tier"`
	Passes            []string          `json:"passes"`
	Findings          map[string]string `json:"findings"`
	ProposedMatches   [][2]string       `json:"proposed_matches"`
	Reread            []rereadEntry     `json:"reread"`
	EqualFingerprints [][]string        `json:"equal_fingerprints,omitempty"`
	PolicySeverity    map[string]string `json:"policy_severity,omitempty"`
	Expect            expectDef         `json:"expect"`
}

// outcome applies a case's decisions the way spec section 8.3 does, and nothing more.
func outcome(entries []entryDef, fs []jFinding) (expectDef, map[string]string) {
	ex := expectDef{Confirmed: []string{}, Merged: []string{}, Dropped: []string{}, Unresolved: []string{}, Groups: []groupDef{}}
	byID := map[string]jFinding{}
	for _, f := range fs {
		byID[f.ID] = f
	}
	rank := map[string]int{"P0": 0, "P1": 1, "P2": 2, "P3": 3}
	policy := map[string]string{}
	for _, f := range fs {
		policy[f.ID] = f.Severity
	}
	groups := map[string][]string{}
	for _, e := range entries {
		switch {
		case e.decision == "keep" && e.adequacy == "inadequate", e.decision == "unresolved":
			ex.Unresolved = append(ex.Unresolved, e.finding)
		case e.decision == "keep", e.decision == "downgrade", e.decision == "rebucket":
			ex.Confirmed = append(ex.Confirmed, e.finding)
		case e.decision == "merge":
			ex.Merged = append(ex.Merged, e.finding)
			groups[e.mergeInto] = append(groups[e.mergeInto], e.finding)
		case e.decision == "drop":
			ex.Dropped = append(ex.Dropped, e.finding)
		}
	}
	for _, t := range sortedStrings(groups) {
		m := groups[t]
		sort.Strings(m)
		ex.Groups = append(ex.Groups, groupDef{t, m})
		// The register has one entry for each field a group disagrees on: severity, bucket.
		sev, bucket := false, false
		for _, id := range m {
			sev = sev || byID[id].Severity != byID[t].Severity
			bucket = bucket || byID[id].Bucket != byID[t].Bucket
			if rank[byID[id].Severity] < rank[policy[t]] {
				policy[t] = byID[id].Severity
			}
		}
		for _, differs := range []bool{sev, bucket} {
			if differs {
				ex.ConflictEntries++
			}
		}
	}
	for _, l := range []*[]string{&ex.Confirmed, &ex.Merged, &ex.Dropped, &ex.Unresolved} {
		sort.Strings(*l)
	}
	return ex, policy
}

func sortedStrings[V any](m map[string]V) []string {
	var k []string
	for s := range m {
		k = append(k, s)
	}
	sort.Strings(k)
	return k
}

func passDefs(name string) []findDef {
	return map[string][]findDef{
		"good-a.json": goodA, "good-b.json": goodB,
		"group-1-a.json": group1A, "group-1-b.json": group1B, "group-2-a.json": group2A, "group-2-b.json": group2B,
		"group-3-a.json": group3A, "group-4-a.json": group4A, "group-4-b.json": group4B,
		"absence-irrelevant-search.json": absenceIrrelevant, "h07-escape.json": h07,
	}[name]
}

func passLens(name string) (pass, lens string) {
	pass, lens = "A", "contract"
	if strings.HasSuffix(name, "-b.json") {
		pass, lens = "B", "control-flow"
	}
	return
}

func buildRuns(t *testing.T, rv *repoView) map[string]runDef {
	runs := map[string]runDef{}
	for _, c := range cases() {
		var fs []jFinding
		rd := runDef{Tier: c.tier, Passes: c.passes, Findings: map[string]string{}}
		for _, p := range c.passes {
			for _, d := range passDefs(p) {
				f, err := toFinding(rv, d)
				if err != nil {
					t.Fatal(err)
				}
				fs = append(fs, f)
				rd.Findings[d.id] = d.item
			}
		}
		rd.ProposedMatches = proposedMatches(fs)
		if rd.ProposedMatches == nil {
			rd.ProposedMatches = [][2]string{}
		}
		tr := triggers(fs)
		for _, f := range fs {
			rd.Reread = append(rd.Reread, rereadEntry{f.ID, tr[f.ID]})
		}
		sort.Slice(rd.Reread, func(i, j int) bool { return rd.Reread[i].Finding < rd.Reread[j].Finding })
		byFP := map[string][]string{}
		for _, f := range fs {
			byFP[fingerprint(f)] = append(byFP[fingerprint(f)], f.ID)
		}
		for _, k := range sortedStrings(byFP) {
			if len(byFP[k]) > 1 {
				sort.Strings(byFP[k])
				rd.EqualFingerprints = append(rd.EqualFingerprints, byFP[k])
			}
		}
		var pol map[string]string
		rd.Expect, pol = outcome(c.entries, fs)
		rd.PolicySeverity = map[string]string{}
		for _, g := range rd.Expect.Groups {
			rd.PolicySeverity[g.Target] = pol[g.Target]
		}
		runs[c.name] = rd
	}
	return runs
}

// ---- the oracle file ----

type oracleFile struct {
	oracleBase
	Conventions map[string]string `json:"conventions"`
	Items       []itemDef         `json:"items"`
	Runs        map[string]runDef `json:"runs"`
	// Rejections holds the submit rejections (bad-*, keyed without .json) and the validate rejections of
	// milestone M1 (schema-bad-*, keyed with .json, the shape acceptance/m1.sh reads).
	Rejections map[string]any `json:"rejections"`
	// Rejections that no static file can show, because the value that triggers them is issued at run time.
	RuntimeRejections map[string]runtimeRejection `json:"runtime_rejections"`
	GroupOnlyFiles    []string                    `json:"group_only_files"`
}

// schemaBad lists the files that `validate` refuses, copied unchanged from the M1 branch, with the error
// code each must produce.
var schemaBad = map[string]string{
	"schema-bad-absence-one-pattern.json": "schema", "schema-bad-hardening-p1.json": "schema",
	"schema-bad-missing-coverage.json": "schema", "schema-bad-skipped-no-reason.json": "schema",
	"schema-bad-tool-only-field.json": "tool-only-field", "schema-bad-unknown-field.json": "schema",
	"schema-bad-wrong-id-prefix.json": "schema",
}

type validateRejection struct {
	Command   string `json:"command"`
	ExitCode  int    `json:"exit_code"`
	ErrorCode string `json:"error_code"`
}

type runtimeRejection struct {
	Pass      string `json:"pass"`
	Exit      int    `json:"exit"`
	Error     string `json:"error"`
	PassState string `json:"pass_state"`
	Note      string `json:"note"`
}

func TestWriteFixtures(t *testing.T) {
	rv := fixRV
	// The good submissions.
	for _, name := range []string{"good-a.json", "good-b.json", "group-1-a.json", "group-1-b.json", "group-2-a.json",
		"group-2-b.json", "group-3-a.json", "group-4-a.json", "group-4-b.json", "absence-irrelevant-search.json", "h07-escape.json"} {
		pass, lens := passLens(name)
		e, err := envelope(rv, pass, lens, passDefs(name))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, "submissions/"+name, marshal(e))
	}
	// The rejected submissions.
	bad, err := badFiles(rv)
	if err != nil {
		t.Fatal(err)
	}
	rej := map[string]rejection{}
	for _, b := range bad {
		writeFile(t, "submissions/"+b.name+".json", b.data)
		rej[b.name] = b.rej
	}
	// The critique plan.
	pf, err := buildPlan(rv)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, "critique-plan.json", marshal(pf))
	// The oracle.
	rejAll := map[string]any{}
	for k, v := range rej {
		rejAll[k] = v
	}
	for k, v := range schemaBad {
		rejAll[k] = validateRejection{"validate", 5, v}
	}
	of := oracleFile{
		oracleBase: baseOf(rv),
		Conventions: map[string]string{
			"run_placeholder": runPlaceholder,
			"sidecar":         "mkfixture DIR writes DIR.sidecar.json next to DIR, outside the repository",
		},
		Items: items, Runs: buildRuns(t, rv), Rejections: rejAll, GroupOnlyFiles: groupOnlyFiles,
		RuntimeRejections: map[string]runtimeRejection{"h08-contamination": {"B", 5, "contamination", "failed",
			"H-08. Pass A's canary token is issued by the tool when pass A is prepared, so the file is built by the gate: good-b.json with the canary read from the packet for pass A added to a claim, submitted as pass B while A is sealed."}},
	}
	writeFile(t, "expected.json", marshal(of))
}
