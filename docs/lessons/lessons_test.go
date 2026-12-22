package docs

// Lesson format, read by TestLessonsMapToChecks. A lesson is one Markdown file in docs/lessons with
//
//	Id: L-<digits>
//	Enforced by: test <file.go> <TestName>
//	Enforced by: fixture <path under fixtures/>
//	Enforced by: schema <path under schemas/> <JSON pointer>
//
// at least one Enforced by line, every path relative to the repository root. The named item must
// exist and must contain the lesson's id: the body of the test function, the fixture file, the
// subtree of the schema at the pointer. An unrelated existing test therefore does not satisfy a lesson.

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	idLine       = regexp.MustCompile(`(?m)^Id:[ \t]*(L-[0-9]+)[ \t]*$`)
	enforcerLine = regexp.MustCompile(`(?m)^Enforced by:[ \t]*(.*?)[ \t]*$`)
)

// lessonProblems checks every lesson in dir against the tree at root. The result maps a lesson file
// name to the stable codes of its problems; a clean lesson is absent.
func lessonProblems(root, dir string) map[string][]string {
	out := map[string][]string{}
	files, _ := filepath.Glob(filepath.Join(dir, "*.md"))
	seen := map[string]string{}
	for _, f := range files {
		name := filepath.Base(f)
		if fi, err := os.Lstat(f); err != nil || !fi.Mode().IsRegular() {
			out[name] = append(out[name], "not-regular") // a link could make a lesson read a file elsewhere
			continue
		}
		text, err := os.ReadFile(f)
		if err != nil {
			out[name] = append(out[name], "unreadable")
			continue
		}
		var codes []string
		m := idLine.FindStringSubmatch(string(text))
		id := ""
		if m == nil {
			codes = append(codes, "no-id")
		} else if id = m[1]; seen[id] != "" {
			codes = append(codes, "duplicate-id")
		} else {
			seen[id] = name
		}
		enf := enforcerLine.FindAllStringSubmatch(string(text), -1)
		if len(enf) == 0 {
			codes = append(codes, "no-enforcer")
		}
		for _, e := range enf {
			if id != "" {
				codes = append(codes, checkItem(root, id, strings.Fields(e[1]))...)
			}
		}
		if len(codes) > 0 {
			out[name] = codes
		}
	}
	return out
}

// checkItem checks one "Enforced by" item: kind, path and, for a test or a schema rule, its name.
func checkItem(root, id string, f []string) []string {
	want := map[string]int{"test": 3, "fixture": 2, "schema": 3}[firstOr(f)]
	if want == 0 || len(f) != want {
		return []string{"enforcer-syntax"}
	}
	rel := filepath.Clean(f[1])
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") {
		return []string{"path-escape"}
	}
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return []string{"missing-file"}
	}
	item := string(data)
	switch f[0] {
	case "test":
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, rel, data, parser.ParseComments)
		if err != nil {
			return []string{"missing-test"}
		}
		item = ""
		for _, d := range file.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == f[2] && fn.Body != nil {
				item = string(data[fset.Position(fn.Body.Pos()).Offset:fset.Position(fn.Body.End()).Offset])
			}
		}
		if item == "" {
			return []string{"missing-test"}
		}
	case "schema":
		var doc any
		if json.Unmarshal(data, &doc) != nil {
			return []string{"missing-file"}
		}
		var ok bool
		if doc, ok = pointer(doc, f[2]); !ok {
			return []string{"pointer-missing"}
		}
		b, _ := json.Marshal(doc)
		item = string(b)
	}
	if !regexp.MustCompile(`\b` + regexp.QuoteMeta(id) + `\b`).MatchString(item) {
		return []string{"id-not-in-item"}
	}
	return nil
}

// pointer resolves an RFC 6901 JSON Pointer: empty is the document, else every token follows a "/",
// "~1" is "/" and "~0" is "~", and an array is indexed by a plain decimal.
func pointer(doc any, ptr string) (any, bool) {
	if ptr == "" {
		return doc, true
	}
	if !strings.HasPrefix(ptr, "/") {
		return nil, false
	}
	for _, tok := range strings.Split(ptr[1:], "/") {
		tok = strings.ReplaceAll(strings.ReplaceAll(tok, "~1", "/"), "~0", "~")
		switch v := doc.(type) {
		case map[string]any:
			var ok bool
			if doc, ok = v[tok]; !ok {
				return nil, false
			}
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(v) || strconv.Itoa(i) != tok {
				return nil, false
			}
			doc = v[i]
		default:
			return nil, false
		}
	}
	return doc, true
}

func firstOr(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func TestLessonsMapToChecks(t *testing.T) {
	root := "testdata"
	t.Run("good_lesson_passes", func(t *testing.T) {
		if got := lessonProblems(root, filepath.Join(root, "good")); len(got) != 0 {
			t.Fatalf("the good fixture lesson has problems: %v", got)
		}
	})
	t.Run("bad_lessons_fail", func(t *testing.T) {
		got := lessonProblems(root, filepath.Join(root, "bad"))
		bad, _ := filepath.Glob(filepath.Join(root, "bad", "*.md"))
		if len(bad) == 0 {
			t.Fatal("no bad fixture lessons")
		}
		for _, f := range bad {
			name := filepath.Base(f)
			want, _, _ := strings.Cut(strings.TrimSuffix(name, ".md"), "__") // name__variant.md expects the code before "__"
			if !slices.Equal(got[name], []string{want}) {
				t.Errorf("%s: want exactly [%s], got %v", name, want, got[name])
			}
		}
	})
	t.Run("symlinked_lesson_is_refused", func(t *testing.T) {
		dir := t.TempDir()
		target, _ := filepath.Abs(filepath.Join(root, "good", "one.md"))
		if err := os.Symlink(target, filepath.Join(dir, "link.md")); err != nil {
			t.Skip("no symlinks here:", err)
		}
		if got := lessonProblems(root, dir)["link.md"]; !slices.Equal(got, []string{"not-regular"}) {
			t.Fatalf("a symlinked lesson must be refused, got %v", got)
		}
	})
	t.Run("repository_lessons", func(t *testing.T) {
		repo := filepath.Join("..", "..")
		dir := filepath.Join(repo, "docs", "lessons")
		files, err := filepath.Glob(filepath.Join(dir, "*.md"))
		if err != nil || len(files) < 2 {
			t.Fatal("the two source audits each require a mapped lesson")
		}
		got := lessonProblems(repo, dir)
		for name, codes := range got {
			t.Errorf("lesson %s: %v", name, codes)
		}
	})
}
