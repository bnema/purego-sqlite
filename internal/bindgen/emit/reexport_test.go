package emit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bnema.dev/purego-sqlite/internal/bindgen/cparse"
)

const reexportHeader = `
#define FOO_OK 0
#define FOO_ERROR 1
#define FOO_BUSY 5
#define FOO_BUSY_SNAPSHOT (FOO_BUSY + 2000)
#define FOO_OK_LOADED (FOO_OK + 1000)
#define FOO_OPEN_READONLY 0x1
`

func reexportFixture() (Config, Reexport) {
	cfg := Config{
		GeneratorName: "foogen",
		Initialisms:   map[string]bool{"OK": true},
		DefineCategory: func(name string) string {
			switch name {
			case "FOO_OK", "FOO_ERROR", "FOO_BUSY":
				return "Result"
			}
			return strings.Split(name, "_")[1]
		},
	}
	rx := Reexport{
		PackageName: "foo", SourceImportPath: "example.org/foo/internal/foocapi",
		ConstsPath: "foo/consts_gen.go", ErrorsPath: "foo/errors_gen.go",
		Errors: ErrorSentinels{
			Category: "Result", TrimPrefix: "FOO_", NamePrefix: "Err",
			ExtendedPrimary: func(expr string) string {
				primary, _, ok := strings.Cut(strings.Trim(expr, "()"), " + ")
				if ok {
					return primary
				}
				return ""
			},
			Initializer: func(code, primary, msg string) string {
				if code == primary {
					return fmt.Sprintf("newFault(%s, 0, %q)", primary, msg)
				}
				return fmt.Sprintf("newFault(%s, %s, %q)", primary, code, msg)
			},
			Exclude:  []string{"FOO_OK"},
			Messages: map[string]string{"FOO_ERROR": "generic error", "FOO_BUSY": `busy "now"`},
			Renames:  map[string]string{"FOO_BUSY_SNAPSHOT": "ErrSnapshot"},
		},
	}
	return cfg, rx
}

func TestGenerateReexports(t *testing.T) {
	cfg, rx := reexportFixture()
	h := cparse.Parse([]byte(reexportHeader), cparse.Config{DefineNamePattern: `FOO_\w+`})
	root := t.TempDir()
	if err := GenerateReexports(root, h.Header, cfg, rx, nil); err != nil {
		t.Fatal(err)
	}
	consts, err := os.ReadFile(filepath.Join(root, rx.ConstsPath))
	if err != nil {
		t.Fatal(err)
	}
	errs, err := os.ReadFile(filepath.Join(root, rx.ErrorsPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`import "example.org/foo/internal/foocapi"`,
		"// OPEN constants.",
		"FOO_OPEN_READONLY = foocapi.FOO_OPEN_READONLY",
		"FOO_OK_LOADED = foocapi.FOO_OK_LOADED",
	} {
		if !strings.Contains(string(consts), want) {
			t.Errorf("consts missing %q:\n%s", want, consts)
		}
	}
	for _, want := range []string{
		`ErrBusy = newFault(FOO_BUSY, 0, "busy \"now\"")`,
		`ErrError = newFault(FOO_ERROR, 0, "generic error")`,
		`ErrSnapshot = newFault(FOO_BUSY, FOO_BUSY_SNAPSHOT, "busy \"now\"")`,
	} {
		if !strings.Contains(string(errs), want) {
			t.Errorf("errors missing %q:\n%s", want, errs)
		}
	}
	for _, unwanted := range []string{"ErrOK", "FOO_OK_LOADED", "FOO_OPEN"} {
		if strings.Contains(string(errs), unwanted) {
			t.Errorf("errors contain excluded %q:\n%s", unwanted, errs)
		}
	}
	if !isValidGo(string(consts)) || !isValidGo(string(errs)) {
		t.Error("generated files are not gofmt-clean Go")
	}
}

func TestGenerateReexportsRejects(t *testing.T) {
	h := cparse.Parse([]byte(reexportHeader), cparse.Config{DefineNamePattern: `FOO_\w+`})
	for _, tc := range []struct {
		name   string
		mutate func(*Reexport)
		want   string
	}{
		{"constant collision", func(rx *Reexport) { rx.Reserved = map[string]bool{"FOO_BUSY": true} }, "constant FOO_BUSY collides"},
		{"sentinel collision", func(rx *Reexport) { rx.Reserved = map[string]bool{"ErrError": true} }, "error sentinel ErrError collides"},
		{"missing message", func(rx *Reexport) { delete(rx.Errors.Messages, "FOO_BUSY") }, "no message for FOO_BUSY"},
		{"stale rename", func(rx *Reexport) { rx.Errors.Renames["FOO_GONE"] = "ErrGone" }, "unknown result code FOO_GONE"},
		{"duplicate name", func(rx *Reexport) { rx.Errors.Renames["FOO_BUSY_SNAPSHOT"] = "ErrBusy" }, "duplicate error sentinel ErrBusy"},
		{"stale exclusion", func(rx *Reexport) { rx.Errors.Exclude = append(rx.Errors.Exclude, "FOO_NOPE") }, "exclusion FOO_NOPE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, rx := reexportFixture()
			tc.mutate(&rx)
			err := GenerateReexports(t.TempDir(), h.Header, cfg, rx, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestReexportCategoryAllowlist(t *testing.T) {
	cfg, rx := reexportFixture()
	h := cparse.Parse([]byte(reexportHeader), cparse.Config{DefineNamePattern: `FOO_\w+`})
	rx.ConstCategories = []string{"Result", "BUSY"}
	root := t.TempDir()
	if err := GenerateReexports(root, h.Header, cfg, rx, nil); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(filepath.Join(root, rx.ConstsPath))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "FOO_OPEN_READONLY") || !strings.Contains(string(out), "FOO_BUSY_SNAPSHOT") {
		t.Fatalf("unexpected public constants:\n%s", out)
	}
	rx.ConstCategories = []string{"Result"}
	if err := GenerateReexports(root, h.Header, cfg, rx, nil); err == nil || !strings.Contains(err.Error(), "FOO_BUSY_SNAPSHOT") {
		t.Fatalf("expected missing sentinel constant error, got %v", err)
	}
}
