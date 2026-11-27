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
	if err := run(filepath.Join(root, defaultHeader), out); err != nil {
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

	// Detect stale files if the generator stops emitting a previously generated port.
	for _, dir := range []string{"internal/capi", "internal/ports/in", "internal/ports/out", "sqlite"} {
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
}
