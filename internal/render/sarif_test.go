package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/EmminiX/crosslens-cli/internal/pass"
	"github.com/EmminiX/crosslens-cli/internal/redact"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// validateSarif checks doc against the vendored SARIF 2.1.0 schema, formats included.
func validateSarif(doc []byte) error {
	raw, err := os.ReadFile(filepath.Join("..", "..", "third_party", "schemas", "sarif-schema-2.1.0.json"))
	if err != nil {
		return err
	}
	sch, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	const url = "https://example.test/sarif-schema-2.1.0.json"
	if err := c.AddResource(url, sch); err != nil {
		return err
	}
	s, err := c.Compile(url)
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		return err
	}
	return s.Validate(inst)
}

// with is the H-07 finding under another id, status, policy severity and fingerprint.
func with(f pass.StoredFinding, id, status, sev string, fp byte) pass.StoredFinding {
	f.ID, f.Status, f.PolicySeverity, f.Severity = id, status, sev, sev
	f.Fingerprint = strings.Repeat(string(fp), 64)
	return f
}

// triples is the sorted list of (finding, fingerprint, level) of a SARIF document.
func triples(t *testing.T, doc []byte) []string {
	t.Helper()
	var log struct {
		Runs []struct {
			Results []struct {
				Level               string            `json:"level"`
				PartialFingerprints map[string]string `json:"partialFingerprints"`
				Properties          struct{ Finding string }
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(doc, &log); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range log.Runs[0].Results {
		out = append(out, fmt.Sprint(r.Properties.Finding, " ", r.PartialFingerprints["crosslensFingerprint/v1"], " ", r.Level))
	}
	sort.Strings(out)
	return out
}

func TestSarifSchema(t *testing.T) {
	var s redact.Scrubber
	run := func(t *testing.T, fs ...pass.StoredFinding) (Report, []byte) {
		in := input(t, fs[0], "T2")
		in.Result.Findings = fs
		rep := Build(in)
		doc, err := rep.SARIF(&s)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateSarif(doc); err != nil {
			t.Fatalf("not valid SARIF 2.1.0: %v", err)
		}
		return rep, doc
	}
	t.Run("full_t2", func(t *testing.T) {
		base := h07(t)
		rep, doc := run(t,
			with(base, "A-0001", "confirmed", "P0", '1'), with(base, "A-0002", "unadjudicated", "P1", '2'),
			with(base, "A-0003", "unresolved", "P2", '3'), with(base, "B-0004", "confirmed", "P3", '4'),
			with(base, "A-0005", "merged", "P0", '5'), with(base, "A-0006", "dropped", "P0", '6'))
		want := []string{"A-0001 " + strings.Repeat("1", 64) + " error", "A-0002 " + strings.Repeat("2", 64) + " error",
			"A-0003 " + strings.Repeat("3", 64) + " warning", "B-0004 " + strings.Repeat("4", 64) + " note"}
		if got := triples(t, doc); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got  %v\nwant %v", got, want)
		}
		if len(rep.Findings) != 6 {
			t.Fatalf("the report holds %d findings", len(rep.Findings))
		}
	})
	t.Run("repeated_anchor", func(t *testing.T) {
		base := h07(t)
		_, doc := run(t, with(base, "A-0001", "confirmed", "P1", 'f'), with(base, "A-0002", "confirmed", "P1", 'f'))
		fp := strings.Repeat("f", 64)
		want := []string{"A-0001 " + fp + " error", "A-0002 " + fp + " error"}
		if got := triples(t, doc); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got  %v\nwant %v", got, want)
		}
	})
}

// A value the scrubber learned from the snapshot is masked in SARIF where a claim quotes it bare,
// and a fresh scrubber would not know it. The URL password has no shape once it stands alone.
func TestSarifUsesTheLearnedScrubber(t *testing.T) {
	const pw = "Qx7vLm2pRt9wZk4n"
	f := with(h07(t), "A-0001", "confirmed", "P1", '1')
	f.Claim = "the password " + pw + " is in the source"
	rep := Build(input(t, f, "T2"))

	fresh, err := rep.SARIF(new(redact.Scrubber))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(fresh), pw) {
		t.Fatal("the value has a shape of its own, so this test proves nothing")
	}
	var learned redact.Scrubber
	learned.Learn("DATABASE_URL = \"postgres://app:" + pw + "@db.internal/main\"")
	doc, err := rep.SARIF(&learned)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(doc), pw) || !strings.Contains(string(doc), "{REDACTED-") {
		t.Fatalf("the learned value was not masked:\n%s", doc)
	}
	if err := validateSarif(doc); err != nil {
		t.Fatal(err)
	}
}
