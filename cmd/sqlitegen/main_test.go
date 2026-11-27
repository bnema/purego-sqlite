package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeneratedFiles(t *testing.T) {
	root := filepath.Join("..", "..")
	out := t.TempDir()
	if err := run("", out); err != nil {
		t.Fatal(err)
	}

	generated := make(map[string]bool)
	if err := fs.WalkDir(os.DirFS(out), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		generated[path] = true
		got, err := os.ReadFile(filepath.Join(out, path))
		if err != nil {
			return err
		}
		want, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			return err
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from generator output; run go generate ./...", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Detect stale files if the generator stops emitting a previously generated file.
	const dir = "internal/capi"
	entries, err := os.ReadDir(filepath.Join(root, dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		path := dir + "/" + entry.Name()
		if !entry.IsDir() && strings.HasSuffix(path, "_gen.go") && !generated[path] {
			t.Errorf("%s was not emitted by the generator", path)
		}
	}
}

func TestVariadicOverrides(t *testing.T) {
	out := t.TempDir()
	header := filepath.Join(out, "test.h")
	if err := os.WriteFile(header, []byte(`
SQLITE_API int sqlite3_config(int, ...);
SQLITE_API int sqlite3_unknown(int, ...);
SQLITE_API char *sqlite3_vsnprintf(int,char*,const char*, va_list);
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(header, out); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"variadic_gen.go", "register_gen.go"} {
		data, err := os.ReadFile(filepath.Join(out, "internal/capi", name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "Sqlite3Unknown") || strings.Contains(string(data), "sqlite3_unknown") {
			t.Errorf("%s emitted a variadic function without an arity override", name)
		}
		if !strings.Contains(string(data), "Sqlite3ConfigAddr") {
			t.Errorf("%s omitted the variadic function with an arity override", name)
		}
	}
}
