package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
	state "github.com/EmminiX/crosslens-cli/internal/run"
	"github.com/EmminiX/crosslens-cli/internal/schema"
	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

// packet and submit are the discover and submit stages (spec 7.1). The critique packet and the
// runner are later milestones and still refuse.
func init() {
	find("packet").handler = packet
	find("submit").handler = submit
}

// submissionCap is the number of rejected submissions after which a pass fails (spec 7.3).
const submissionCap = 5

const (
	stateFile    = state.StateFile
	canariesFile = "canaries.json"
	receiptsFile = "receipts.json"
)

func stateErr(exit int, code, format string, a ...any) error {
	return &state.Error{Exit: exit, Code: code, Msg: fmt.Sprintf(format, a...)}
}

func passFile(p string) string { return "pass-" + p + ".json" }

// passArg returns the --pass value, or a usage message.
func passArg(p parsed) (string, string) {
	v := p.flags["pass"]
	if len(v) == 0 {
		return "", "missing --pass A|B"
	}
	if pn := v[len(v)-1]; pn == "A" || pn == "B" {
		return pn, ""
	}
	return "", "--pass must be A or B"
}

func missing(err error) bool {
	var c coded
	return errors.As(err, &c) && c.ErrCode() == "state-missing"
}

// readJSON reads a committed state file into v. A file the run does not have yet is left zero.
func readJSON(tx *state.Tx, name string, v any) error {
	b, err := tx.Read(name)
	if err != nil {
		if missing(err) {
			return nil
		}
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return stateErr(exitState, "state-corrupt", "%s is not valid", name)
	}
	return nil
}

func writeJSON(tx *state.Tx, name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return tx.Write(name, append(b, '\n'))
}

// openPass reads the run state and returns the named pass, or the refusal for a pass that is not
// declared or not open.
func openPass(tx *state.Tx, pn string, mustBeOpen bool) (state.State, state.PassState, error) {
	var st state.State
	if err := readJSON(tx, stateFile, &st); err != nil {
		return st, state.PassState{}, err
	}
	ps, ok := st.Passes[pn]
	switch {
	case !ok:
		return st, ps, stateErr(exitState, "pass-not-declared", "pass %s is not declared by this run", pn)
	case mustBeOpen && ps.State != "open":
		return st, ps, stateErr(exitState, "pass-not-open", "pass %s is %s, not open", pn, ps.State)
	}
	return st, ps, nil
}

func packet(p parsed, stdout, stderr io.Writer) int {
	const cmd = "packet"
	// Handle critique packet
	if len(p.flags["critique"]) > 0 {
		return critiquePacket(p, stdout, stderr)
	}
	pn, bad := passArg(p)
	if bad != "" {
		return usage(cmd, stderr, "%s", bad)
	}
	if len(p.flags["out"]) == 0 {
		return usage(cmd, stderr, "missing --out <file>")
	}
	out := p.flags["out"][len(p.flags["out"])-1]
	r, l, _, err := openRun(p)
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	// The packet is never written inside the audited repository, as given or through a link.
	roots, err := r.Roots()
	if err == nil {
		err = state.CheckOutside(roots, out)
	}
	// Nor inside the run's own state directory, where it could truncate the run's files.
	if err == nil && state.CheckOutside([]string{r.Dir}, out) != nil {
		err = stateErr(exitInput, "inside-run-dir", "--out is inside the run's state directory")
	}
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	// A link as the last component is refused: a dangling one could lead into the target after the
	// check above, and an existing file would keep its old mode.
	if fi, lerr := os.Lstat(out); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return refuse(cmd, stateErr(exitInput, "out-is-link", "--out is a link, give the path of a file"), stdout, stderr)
	}
	m := &l.Manifest
	var size int
	var tmp string // the packet is written aside, and renamed into place just before the state commits
	err = r.Update(cmd, func(tx *state.Tx) error {
		st, ps, err := openPass(tx, pn, true)
		if err != nil {
			return err
		}
		canaries := map[string]string{}
		if err := readJSON(tx, canariesFile, &canaries); err != nil {
			return err
		}
		if canaries[pn] == "" {
			canaries[pn] = pass.NewCanary()
		}
		in := pass.PacketInput{Run: m.Run, Pass: pn, Lens: m.Lenses[pn], Snapshot: m.Digest, Commit: m.Commit,
			Canary: canaries[pn], CoverageMode: m.Coverage(), DeclaredPasses: len(m.Passes), SubmitCommand: fmt.Sprintf("crosslens submit --run %s --pass %s <envelope.json>", m.Run, pn)}
		sc := m.Scope()
		in.SelectedBytes, in.ExcludedByOperator, in.ExcludedByPolicy = sc.Selected.Bytes, sc.ExcludedByOperator.Files, sc.ExcludedByPolicy.Files
		for _, f := range m.Selected {
			in.Inventory = append(in.Inventory, pass.InventoryFile{Path: f.Path, Size: f.Size, SHA256: f.SHA256})
		}
		b, err := pass.Packet(in)
		if err != nil {
			return err
		}
		f, err := os.CreateTemp(filepath.Dir(out), ".crosslens-packet-*") // created 0600, never follows a link
		if err != nil {
			return stateErr(exitInput, "out-not-writable", "cannot write the packet file: %v", err)
		}
		tmp = f.Name()
		_, werr := f.Write(b)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return stateErr(exitInput, "out-not-writable", "cannot write the packet file: %v", werr)
		}
		size = len(b)
		ps.Packets++
		st.Passes[pn] = ps
		if err := writeJSON(tx, canariesFile, canaries); err != nil {
			return err
		}
		if err := writeJSON(tx, stateFile, st); err != nil {
			return err
		}
		// The rename is the last step before the commit: if it fails nothing is committed, so the
		// run never counts a packet the operator did not get.
		if rerr := os.Rename(tmp, out); rerr != nil {
			return stateErr(exitInput, "out-not-writable", "cannot write the packet file: %v", rerr)
		}
		return nil
	})
	if err != nil {
		if tmp != "" {
			os.Remove(tmp)
		}
		return refuse(cmd, err, stdout, stderr)
	}
	b, _ := json.Marshal(struct {
		Pass  string `json:"pass"`
		Out   string `json:"out"`
		Bytes int    `json:"bytes"`
	}{pn, out, size})
	fmt.Fprintf(stdout, "%s\n", b)
	return exitOK
}

type verdict struct {
	exit int
	body map[string]any
}

func submit(p parsed, stdout, stderr io.Writer) int {
	const cmd = "submit"
	if len(p.flags["critique"]) > 0 {
		return submitCritique(p, stdout, stderr)
	}
	pn, bad := passArg(p)
	if bad != "" {
		return usage(cmd, stderr, "%s", bad)
	}
	r, l, _, err := openRun(p)
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	f, err := openFile(p.pos[0], cmd, stderr)
	if err != nil {
		return exitInput
	}
	defer f.Close()
	// One byte past the cap is enough for the size rule to see the file is too big.
	doc, err := io.ReadAll(io.LimitReader(f, schema.MaxEnvelopeBytes+1))
	if err != nil {
		fmt.Fprintf(stderr, "crosslens %s: cannot read the file %q: %v\n", cmd, p.pos[0], err)
		return exitInput
	}
	m := &l.Manifest
	var v verdict
	err = r.Update(cmd, func(tx *state.Tx) error {
		v, err = sealPass(tx, m, pn, doc, func() (io.Reader, error) {
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return nil, stateErr(exitInput, "unreadable", "cannot read the file %q: %v", p.pos[0], err)
			}
			return io.LimitReader(f, 1<<30), nil
		}, nil, false)
		return err
	})
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	return printVerdict(cmd, v, stdout, stderr)
}

// sealPass checks one submitted envelope against the run and seals the pass when it passes. It is
// the one path of `submit`, and, with a runner record, of `run` (M8). reread streams the file
// again from its start, for the contamination check past the size cap, or always when whole is
// set (a runner reply, where doc is only the envelope cut from it); it is not called when the
// bytes are all the envelope holds.
func sealPass(tx *state.Tx, m *state.Manifest, pn string, doc []byte, reread func() (io.Reader, error), rec *pass.RunnerRecord, whole bool) (verdict, error) {
	sum := sha256.Sum256(doc)
	digest := hex.EncodeToString(sum[:])
	inv := make([]string, len(m.Selected))
	for i, f := range m.Selected {
		inv[i] = f.Path
	}
	st, ps, err := openPass(tx, pn, false)
	if err != nil {
		return verdict{}, err
	}
	if ps.State == "sealed" && ps.Envelope == digest {
		return sealedVerdict(tx, pn, ps)
	}
	if ps.State != "open" {
		return verdict{}, stateErr(exitState, "pass-not-open", "pass %s is %s, not open", pn, ps.State)
	}
	var receipts []pass.Receipt
	canaries := map[string]string{}
	if err := readJSON(tx, receiptsFile, &receipts); err != nil {
		return verdict{}, err
	}
	if err := readJSON(tx, canariesFile, &canaries); err != nil {
		return verdict{}, err
	}
	other, err := otherPass(tx, m, st, pn, receipts, canaries)
	if err != nil {
		return verdict{}, err
	}
	// A file past the size cap is still streamed whole for the other pass's canary and ids, so the
	// size verdict cannot hide a copy that sits beyond the bytes held for the other checks.
	beyond := false
	if (whole || len(doc) > schema.MaxEnvelopeBytes) && (other.Canary != "" || len(other.FindingIDs) > 0 || len(other.CoverageIDs) > 0) {
		rs, err := reread()
		if err != nil {
			return verdict{}, err
		}
		if beyond, err = pass.ContaminatedReader(rs, other); err != nil {
			return verdict{}, stateErr(exitInput, "unreadable", "read error: %v", err)
		}
	}
	served, err := coverageServed(tx, m, pn)
	if err != nil {
		return verdict{}, err
	}
	res, err := pass.Check(pass.Input{Beyond: beyond, Doc: doc, Run: m.Run, Pass: pn, Lens: m.Lenses[pn], Snapshot: m.Digest, Inventory: inv,
		Src: snapshot.NewReader(background(), &m.Snapshot), Other: other, NextReceipt: len(receipts) + 1, Now: time.Now(), Runner: rec, DiscoveryServed: &served})
	if err != nil {
		return verdict{}, err
	}
	if len(res.Errors) > 0 {
		// Nothing of the rejected file is kept: only the counter moves.
		ps.Rejections++
		v := verdict{exitValidation, map[string]any{"error": res.Errors[0].Code, "errors": res.Errors}}
		switch {
		case res.Contaminated:
			ps.State, ps.Reason = "failed", "contamination"
		case ps.Rejections >= submissionCap:
			ps.State, ps.Reason = "failed", "submission-cap"
			v = verdict{exitLimit, map[string]any{"error": "submission-cap", "errors": res.Errors}}
		}
		v.body["pass"], v.body["pass_state"], v.body["rejections"] = pn, ps.State, ps.Rejections
		st.Passes[pn] = ps
		return v, writeJSON(tx, stateFile, st)
	}
	ps.State, ps.Envelope = "sealed", digest
	st.Passes[pn] = ps
	if err := tx.Write(passFile(pn), append(res.Stored, '\n')); err != nil {
		return verdict{}, err
	}
	if err := writeJSON(tx, receiptsFile, append(receipts, res.Receipts...)); err != nil {
		return verdict{}, err
	}
	if err := writeJSON(tx, stateFile, st); err != nil {
		return verdict{}, err
	}
	return verdict{exitOK, map[string]any{"pass": pn, "pass_state": "sealed", "findings": len(res.FindingIDs), "receipts": len(res.Receipts), "envelope_sha256": digest}}, nil
}

// printVerdict writes a submit result. Diagnostics go through the one redaction step too.
func printVerdict(cmd string, v verdict, stdout, stderr io.Writer) int {
	var s redact.Scrubber
	raw, _ := json.Marshal(v.body)
	clean, _, err := s.JSON(raw)
	if err != nil {
		return refuse(cmd, err, stdout, stderr)
	}
	fmt.Fprintf(stdout, "%s\n", clean)
	if v.exit != exitOK {
		message := fmt.Sprint(v.body["error"])
		if errs, ok := v.body["errors"].([]schema.Error); ok {
			lines := make([]string, 0, len(errs))
			for _, e := range errs {
				lines = append(lines, e.Code+": "+e.Rule)
			}
			message = strings.Join(lines, "; ")
		}
		fmt.Fprintf(stderr, "crosslens %s: %s\n", cmd, message)
	}
	return v.exit
}

// otherPass describes the sealed pass on the other side of the run for the contamination check.
func otherPass(tx *state.Tx, m *state.Manifest, st state.State, pn string, receipts []pass.Receipt, canaries map[string]string) (*pass.Other, error) {
	on := map[string]string{"A": "B", "B": "A"}[pn]
	o := &pass.Other{Canary: canaries[on]}
	log, err := coverageLog(tx, m, on)
	if err != nil {
		return nil, err
	}
	for _, rc := range log.Records {
		o.CoverageIDs = append(o.CoverageIDs, rc.ID)
	}
	if st.Passes[on].State != "sealed" {
		return o, nil
	}
	var sp pass.StoredPass
	if err := readJSON(tx, passFile(on), &sp); err != nil {
		return nil, err
	}
	for _, f := range sp.Findings {
		o.FindingIDs = append(o.FindingIDs, f.ID)
	}
	for _, rc := range receipts {
		if rc.IssuedTo == on {
			o.ReceiptIDs = append(o.ReceiptIDs, rc.ID)
		}
	}
	return o, nil
}

// sealedVerdict is the first result again, for a byte-identical resubmit. It holds counts only.
func sealedVerdict(tx *state.Tx, pn string, ps state.PassState) (verdict, error) {
	var sp pass.StoredPass
	var receipts []pass.Receipt
	if err := readJSON(tx, passFile(pn), &sp); err != nil {
		return verdict{}, err
	}
	if err := readJSON(tx, receiptsFile, &receipts); err != nil {
		return verdict{}, err
	}
	n := 0
	for _, rc := range receipts {
		if rc.IssuedTo == pn {
			n++
		}
	}
	return verdict{exitOK, map[string]any{"pass": pn, "pass_state": "sealed", "findings": len(sp.Findings), "receipts": n, "envelope_sha256": ps.Envelope}}, nil
}
