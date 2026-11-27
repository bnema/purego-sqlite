package bindgen_test

import (
	"bufio"
	"bytes"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestIsolation(t *testing.T) {
	prefix := modulePath(t) + "/internal/bindgen"
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		ext := filepath.Ext(path)
		if entry.IsDir() || path == "isolation_test.go" || (ext != ".go" && ext != ".tmpl") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if ext == ".go" {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, src, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range file.Imports {
				importPath, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				if importPath == prefix || strings.HasPrefix(importPath, prefix+"/") {
					start := fset.Position(spec.Path.Pos()).Offset
					end := fset.Position(spec.Path.End()).Offset
					// Mask just the literal, preserving offsets and line numbers.
					for i := start; i < end; i++ {
						src[i] = ' '
					}
				} else if first, _, _ := strings.Cut(importPath, "/"); strings.Contains(first, ".") {
					t.Errorf("%s: non-stdlib import %q", fset.Position(spec.Pos()), importPath)
				}
			}
		}
		for i, line := range bytes.Split(src, []byte("\n")) {
			if bytes.Contains(bytes.ToLower(line), []byte("sqlite")) {
				t.Errorf("%s:%d: library-specific text", path, i+1)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func modulePath(t *testing.T) string {
	t.Helper()
	f, err := os.Open("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && fields[0] == "module" {
			if strings.HasPrefix(fields[1], `"`) || strings.HasPrefix(fields[1], "`") {
				path, err := strconv.Unquote(fields[1])
				if err != nil {
					t.Fatal(err)
				}
				return path
			}
			return fields[1]
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	t.Fatal("go.mod does not declare a module")
	return ""
}
