package snapshot

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// operating-system packages that only reader.go may import, and the os calls that open or list a
// file without a root, which not even reader.go may make. Stat and Lstat are allowed in reader.go:
// they read metadata of the path the operator named (Locate) and no file bytes.
var (
	readerOnlyImports = []string{"os", "os/exec", "io/ioutil", "io/fs", "syscall", "path/filepath", "net", "net/http"}
	rootlessOSCalls   = []string{"Open", "OpenFile", "ReadFile", "ReadDir", "Readlink", "DirFS", "Create", "CreateTemp", "WriteFile"}
)

// breaches lists the ways one source file steps outside the one reader. isReader is true for the
// file that is allowed to touch the operating system.
func breaches(name, src string, isReader bool) []string {
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		return []string{name + ": " + err.Error()}
	}
	var out []string
	for _, im := range f.Imports {
		p := strings.Trim(im.Path.Value, `"`)
		for _, bad := range readerOnlyImports {
			if p == bad && !isReader {
				out = append(out, name+": imports "+p)
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "os" {
				for _, c := range rootlessOSCalls {
					if sel.Sel.Name == c {
						out = append(out, name+": calls os."+c+" outside a root")
					}
				}
			}
		}
		return true
	})
	return out
}

func TestOnlyRootReader(t *testing.T) {
	t.Run("detects_planted_violations", func(t *testing.T) {
		for src, want := range map[string]string{
			"package p\nimport \"os\"\nfunc f() { os.ReadFile(\"x\") }":     "os.ReadFile",
			"package p\nimport \"os/exec\"\nvar _ = exec.Command":           "imports os/exec",
			"package p\nimport (\"io/fs\")\nvar _ fs.FS":                    "imports io/fs",
			"package p\nimport \"path/filepath\"\nvar _ = filepath.WalkDir": "imports path/filepath",
		} {
			if b := breaches("planted.go", src, false); !strings.Contains(strings.Join(b, "\n"), want) {
				t.Errorf("a planted violation (%s) went unnoticed: %v", want, b)
			}
		}
		if b := breaches("planted.go", "package p\nimport \"os\"\nfunc f() { os.Open(\"x\") }", true); len(b) != 1 {
			t.Errorf("os.Open must be refused even in the reader file: %v", b)
		}
	})
	t.Run("silent_on_good_input", func(t *testing.T) {
		if b := breaches("good.go", "package p\nimport (\"bytes\"; \"strings\")\nvar _ = bytes.Equal\nvar _ = strings.Cut", false); len(b) != 0 {
			t.Errorf("good source flagged: %v", b)
		}
		if b := breaches("reader.go", "package p\nimport \"os\"\nfunc f() { r, _ := os.OpenRoot(\"x\"); r.Open(\"y\") }", true); len(b) != 0 {
			t.Errorf("the reader's own root use flagged: %v", b)
		}
	})
	t.Run("package", func(t *testing.T) {
		files, err := filepath.Glob("*.go")
		if err != nil || len(files) == 0 {
			t.Fatal("no source files found", err)
		}
		seen := 0
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			seen++
			for _, br := range breaches(f, string(b), f == "reader.go") {
				t.Error(br)
			}
		}
		if seen < 4 {
			t.Fatalf("only %d source files checked", seen)
		}
	})
}
