package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bnema.dev/purego-sqlite/internal/bindgen/classify"
)

func TestGeneratedFiles(t *testing.T) {
	root := filepath.Join("..", "..")
	out := t.TempDir()
	if err := run("", root, out); err != nil {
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
	for _, dir := range []string{"internal/capi", "cmd/sqlitegen", "sqlite"} {
		entries, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			path := dir + "/" + entry.Name()
			if !entry.IsDir() && (strings.HasSuffix(path, "_gen.go") || strings.HasSuffix(path, "_gen.tsv")) && !generated[path] {
				t.Errorf("%s was not emitted by the generator", path)
			}
		}
	}
	if !generated[coverageReport] {
		t.Errorf("%s was not emitted by the generator", coverageReport)
	}
}

// maxUnclassified is the number of coverage rows whose reason starts with
// "ambiguous-" or "unclaimed". It must only decrease: lower it whenever new
// rules or annotations classify more functions.
const maxUnclassified = 195

func TestCoverageRatchet(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", coverageReport))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "# safe=") || lines[1] != "c_name\tstatus\tgo_symbol\twrapper\treason" {
		t.Fatalf("malformed coverage report header: %q", lines[:min(2, len(lines))])
	}
	unclassified := 0
	for _, line := range lines[2:] {
		fields := strings.Split(line, "\t")
		if len(fields) != 5 {
			t.Fatalf("malformed coverage row %q", line)
		}
		if classify.Unclassified(fields[4]) {
			unclassified++
		}
	}
	if unclassified > maxUnclassified {
		t.Errorf("%d unclassified functions, more than the ratchet of %d", unclassified, maxUnclassified)
	} else if unclassified < maxUnclassified {
		t.Logf("%d unclassified functions; lower maxUnclassified from %d", unclassified, maxUnclassified)
	}
}

func TestVariadicOverrides(t *testing.T) {
	out := t.TempDir()
	header := filepath.Join(out, "test.h")
	if err := os.WriteFile(header, []byte(`
SQLITE_API int sqlite3_config(int, ...);
SQLITE_API int sqlite3_unknown(int, ...);
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(header, filepath.Join("..", ".."), out); err != nil {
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

func TestNullableOverrides(t *testing.T) {
	spec := classify.Spec{Annotations: map[string]classify.Annotation{"sqlite3_txn_state": {Nullable: []int{1}}}}
	base := map[string]map[int]string{"sqlite3_vsnprintf": {1: "*byte"}}
	got, err := nullableOverrides(base, spec)
	if err != nil {
		t.Fatal(err)
	}
	if got["sqlite3_txn_state"][1] != "*byte" || got["sqlite3_vsnprintf"][1] != "*byte" {
		t.Fatalf("overrides: %v", got)
	}
	if _, ok := base["sqlite3_txn_state"]; ok {
		t.Fatal("base overrides were modified")
	}
	base["sqlite3_txn_state"] = map[int]string{1: "uintptr"}
	if _, err := nullableOverrides(base, spec); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("got %v, want conflict", err)
	}
}
