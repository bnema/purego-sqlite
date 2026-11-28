package emit

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/cparse"
)

func TestGenerateSafety(t *testing.T) {
	for _, tc := range []struct {
		name, decl, want string
		configure        func(*Config, *cparse.Config)
	}{
		{"conflict", "typedef void (*foo_t)(int); typedef double foo_t;", "conflicting typedef foo_t", nil},
		{"unmapped", "FOO_API mystery foo_bad(void);", `foo_bad return: unmapped by-value type "mystery"`, nil},
		{"unmapped param", "FOO_API void foo_bad(mystery value);", `foo_bad parameter 0: unmapped by-value type "mystery"`, nil},
		{"unknown override", "FOO_API void foo_ok(void);", "unknown function foo_bad", func(c *Config, _ *cparse.Config) {
			c.ParamOverrides = map[string]map[int]ParamOverride{"foo_bad": {0: {From: "char*", To: "*byte"}}}
		}},
		{"bad index", "FOO_API void foo_ok(void);", "index 0 out of range", func(c *Config, _ *cparse.Config) {
			c.ParamOverrides = map[string]map[int]ParamOverride{"foo_ok": {0: {From: "char*", To: "*byte"}}}
		}},
		{"bad path", "FOO_API void foo_ok(void);", "non-local output path", func(c *Config, _ *cparse.Config) { c.Files = append(c.Files, File{"functions.tmpl", "../escape.go"}) }},
		{"bad function name", "FOO_API void foo_ok(void);", "invalid Go function name", func(p *Config, _ *cparse.Config) { p.NameTransform = func(string) string { return "not-valid" } }},
		{"bad parameter name", "FOO_API void foo_ok(int arg);", "invalid Go parameter name", func(p *Config, _ *cparse.Config) {
			p.NameTransform = func(s string) string {
				if s == "arg" {
					return ""
				}
				return "FooOK"
			}
		}},
		{"negative arity", "FOO_API void foo_ok(int, ...);", "negative variadic arity", func(c *Config, _ *cparse.Config) {
			c.Overrides = []cmodel.Override{{Name: "foo_ok", Arities: []int{-1}}}
		}},
		{"duplicate arity", "FOO_API void foo_ok(int, ...);", "duplicate variadic arity", func(c *Config, _ *cparse.Config) {
			c.Overrides = []cmodel.Override{{Name: "foo_ok", Arities: []int{1, 1}}}
		}},
		{"below fixed", "FOO_API void foo_ok(int, ...);", "below 1 fixed parameters", selectArity(0)},
		{"above native limit", "FOO_API void foo_ok(int, ...);", "exceeds SyscallN limit 15", selectArity(16)},
		{"configured limit", "FOO_API void foo_ok(int, ...);", "exceeds SyscallN limit 2", func(c *Config, p *cparse.Config) { c.MaxSyscallArgs = 2; selectArity(3)(c, p) }},
		{"native limit", "FOO_API void foo_ok(int, ...);", "", selectArity(15)},
		{"unselected variadic", "FOO_API void foo_ok(mystery, ...);", "", nil},
		{"selected variadic", "FOO_API void foo_ok(mystery, ...);", "unmapped by-value type", selectArity(1)},
		{"unknown function override", "FOO_API void foo_other(void);", "function override for unknown function", selectArity(1)},
		{"float parameter", "FOO_API void foo_ok(double, ...);", "parameter 0 needs floating-point ABI", selectArity(1)},
		{"float result", "FOO_API double foo_ok(int, ...);", "return needs floating-point ABI", selectArity(1)},
		{"explicit skip", "FOO_API double foo_ok(int, ...);", "", func(c *Config, _ *cparse.Config) { c.Overrides = []cmodel.Override{{Name: "foo_ok", Skip: true}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, pc := safetyConfig()
			if tc.configure != nil {
				tc.configure(&cfg, &pc)
			}
			h := cparse.Parse([]byte(tc.decl), pc)
			if len(h.Unsupported) != 0 {
				t.Fatal(h.Unsupported)
			}
			dir := t.TempDir()
			err := Generate(dir, h.Header, cfg, nil)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			if entries, e := os.ReadDir(dir); e != nil || len(entries) != 0 {
				t.Fatalf("wrote files before validation: %v, %v", entries, e)
			}
		})
	}
}

func safetyConfig() (Config, cparse.Config) {
	types := map[string]string{"int": "int32", "double": "float64", "char*": "string"}
	return Config{PackageName: "bindings", GeneratorName: "testgen", CTypes: types, Files: []File{{"functions.tmpl", "functions.go"}}}, cparse.Config{APIMacro: "FOO_API", FunctionNamePattern: `foo_\w+`}
}

func TestGeneratedSignaturesTypeCheck(t *testing.T) {
	cfg, pc := safetyConfig()
	cfg.TypedefChoice = map[string]string{"foo_cb": "funcptr"}
	cfg.ReturnTypes = map[string]string{"char*": "*byte"}
	cfg.ParamOverrides = map[string]map[int]ParamOverride{"foo_write": {0: {From: "char*", To: "*byte"}}}
	h := cparse.Parse([]byte(`
typedef char *foo_buf;
typedef foo_buf foo_alias;
typedef void (*foo_cb)(int first);
typedef void (*foo_cb)(int second);
typedef double foo_cb;
FOO_API foo_alias foo_read(foo_cb cb, int x, int X, int x1);
FOO_API void foo_write(char *buf, struct opaque *p);
`), pc)
	if len(h.Unsupported) != 0 {
		t.Fatal(h.Unsupported)
	}
	dir := t.TempDir()
	if err := Generate(dir, h.Header, cfg, nil); err != nil {
		t.Fatal(err)
	}
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, filepath.Join(dir, "functions.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	checker := types.Config{Importer: importer.Default()}
	pkg, err := checker.Check("bindings", fs, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"FooRead": "func(cb uintptr, x int32, x2 int32, x1 int32) *byte", "FooWrite": "func(buf *byte, p unsafe.Pointer)"} {
		obj := pkg.Scope().Lookup(name)
		if obj == nil || obj.Type().String() != want {
			t.Errorf("%s: got %v, want %s", name, obj, want)
		}
	}
}

func selectArity(n int) func(*Config, *cparse.Config) {
	return func(c *Config, _ *cparse.Config) {
		c.Overrides = []cmodel.Override{{Name: "foo_ok", Arities: []int{n}}}
	}
}
