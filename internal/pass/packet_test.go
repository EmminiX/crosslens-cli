package pass

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func packetInput() PacketInput {
	return PacketInput{Run: "run-1", Pass: "A", Lens: "contract", Snapshot: "sha256:x", Commit: "c0ffee", Canary: "CANARY-0123",
		Inventory: []InventoryFile{{"svc/objects.py", 90, strings.Repeat("b", 64)}}, SubmitCommand: "crosslens submit --run run-1 --pass A <envelope.json>"}
}

func TestPacket(t *testing.T) {
	b, err := Packet(packetInput())
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Schema, Run, Pass, Canary string
		Lens                      struct{ Name, Text string }
		Inventory                 []InventoryFile
		Schemas                   map[string]json.RawMessage
		Policy                    []string
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Schema != "crosslens.packet/1" || doc.Canary != "CANARY-0123" || doc.Lens.Name != "contract" || !strings.Contains(doc.Lens.Text, "Lens: contract") {
		t.Errorf("packet header: %+v", doc)
	}
	if len(doc.Inventory) != 1 || len(doc.Schemas["envelope"]) == 0 || len(doc.Schemas["finding"]) == 0 || len(doc.Policy) == 0 {
		t.Errorf("packet body: %+v", doc)
	}
	for _, lens := range []string{"control-flow", "chain"} {
		in := packetInput()
		in.Lens = lens
		if _, err := Packet(in); err != nil {
			t.Errorf("lens %s: %v", lens, err)
		}
	}
	in := packetInput()
	in.Lens = "no-such-lens"
	if _, err := Packet(in); err == nil {
		t.Error("an unknown lens built a packet")
	}
}

func TestPacketIsRedacted(t *testing.T) {
	in := packetInput()
	tok := "gh" + "p_" + strings.Repeat("a1B2c3", 7)
	in.SubmitCommand = "crosslens submit " + tok
	b, err := Packet(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), tok) || !strings.Contains(string(b), "REDACTED-vcs-token") {
		t.Error("a token-shaped value reached the packet")
	}
}

// A learned value inside an ordinary-looking path is spliced in after KnownLeaks.
func TestPacketRefusesLearnedSecretInOrdinaryPath(t *testing.T) {
	const pw = "learnedsecretvalue"
	path := "docs/" + pw + ".md"
	if !ordinaryName(path) {
		t.Fatal("fixture path must look ordinary")
	}
	in := packetInput()
	in.SubmitCommand = "crosslens submit https://user:" + pw + "@example.test/db"
	in.Inventory = append(in.Inventory, InventoryFile{Path: path, Size: 1, SHA256: strings.Repeat("d", 64)})
	b, err := Packet(in)
	if err == nil || strings.Contains(string(b), pw) {
		t.Fatalf("packet kept a learned secret in a path: %v %s", err, b)
	}
}

func TestPacketRefusesATokenShapedPath(t *testing.T) {
	in := packetInput()
	in.Inventory = append(in.Inventory, InventoryFile{Path: "svc/" + "gh" + "p_" + strings.Repeat("a1B2c3", 7) + ".py", Size: 1, SHA256: strings.Repeat("c", 64)})
	_, err := Packet(in)
	var pe *PathError
	if !errors.As(err, &pe) || pe.Count != 1 || pe.ExitCode() != 3 || pe.ErrCode() != "path-redacted" || strings.Contains(err.Error(), "p_") {
		t.Fatalf("got %v", err)
	}
}

func TestPacketKeepsOrdinaryNamesThatHoldAShapeFragment(t *testing.T) {
	in := packetInput()
	names := []string{"docs/sk-learn-compatibility-guide.md", "data/0b9f2c1e-7a4d-4e1b-9c3a-5d6e7f8a9b0c.json", "blobs/" + strings.Repeat("ab12", 16) + ".bin"}
	for _, n := range names {
		in.Inventory = append(in.Inventory, InventoryFile{Path: n, Size: 1, SHA256: strings.Repeat("d", 64)})
	}
	b, err := Packet(in)
	if err != nil {
		t.Fatalf("ordinary names were refused: %v", err)
	}
	for _, n := range names {
		if !strings.Contains(string(b), n) {
			t.Errorf("%s is not listed as given", n)
		}
	}
	// A fragment with digits or capitals is shaped like a key, and the name is refused.
	in.Inventory = append(in.Inventory, InventoryFile{Path: "docs/sk-" + strings.Repeat("Ab3", 8) + ".md", Size: 1, SHA256: strings.Repeat("e", 64)})
	var pe *PathError
	if _, err := Packet(in); !errors.As(err, &pe) || pe.Count != 1 {
		t.Fatalf("got %v", err)
	}
}

func TestCoveragePacket(t *testing.T) {
	packet := func(t *testing.T, in PacketInput) string {
		t.Helper()
		b, err := Packet(in)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	t.Run("full_rules", func(t *testing.T) {
		in := packetInput()
		in.CoverageMode = "full"
		got := packet(t, in)
		for _, want := range []string{"coverage_mode", "full", "Read each required file in full", "discovery windows", "400-line chunks"} {
			if !strings.Contains(got, want) {
				t.Errorf("packet does not contain %q", want)
			}
		}
	})
	t.Run("source_total", func(t *testing.T) {
		in := packetInput()
		in.Inventory = []InventoryFile{{Path: "a.go", Size: 1}, {Path: "b.go", Size: 4}, {Path: "c.go", Size: 5}}
		var doc struct {
			Scope struct {
				SourceTokens int64 `json:"source_tokens_per_pass"`
			}
		}
		if err := json.Unmarshal([]byte(packet(t, in)), &doc); err != nil || doc.Scope.SourceTokens != 4 {
			t.Fatalf("source tokens %d, err %v", doc.Scope.SourceTokens, err)
		}
	})
	t.Run("class_partition", func(t *testing.T) {
		in := packetInput()
		in.Inventory = []InventoryFile{{Path: "tests/a.go", Size: 4}, {Path: "docs/a.md", Size: 5}, {Path: "pkg/a.go", Size: 8}, {Path: "testdata/a.txt", Size: 1}}
		var doc struct {
			Scope struct {
				Classes []sourceClass `json:"source_by_class"`
			}
		}
		if err := json.Unmarshal([]byte(packet(t, in)), &doc); err != nil {
			t.Fatal(err)
		}
		want := []sourceClass{{Class: "tests", Files: 1, Bytes: 4, SourceTokens: 1}, {Class: "docs", Files: 2, Bytes: 6, SourceTokens: 3}, {Class: "other", Files: 1, Bytes: 8, SourceTokens: 2}}
		if !reflect.DeepEqual(doc.Scope.Classes, want) {
			t.Fatalf("classes %+v, want %+v", doc.Scope.Classes, want)
		}
	})
	t.Run("no_peer_content", func(t *testing.T) {
		in := packetInput()
		in.Canary = "CANARY-OWN"
		got := packet(t, in)
		if strings.Contains(got, "CANARY-PEER") || strings.Contains(got, "pass B's packet") {
			t.Fatalf("packet exposes peer content: %s", got)
		}
	})
}
