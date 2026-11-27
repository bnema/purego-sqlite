package emit

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

// Config describes generated source and selection of bindings.
type Config struct {
	MaxSyscallArgs         int  // target argument-word limit; zero uses the portable default of 15
	AllowMissingOverrides  bool // warn instead of failing for overrides absent from a partial header
	Initialisms            map[string]bool
	NameTransform          func(string) string
	ReturnTypes            map[string]string // result-specific mappings, before shared CTypes
	DefineCategory         func(string) string
	PackageName            string
	GeneratorName          string
	PuregoImportPath       string // import must declare package purego
	RegisterComment        string // complete comment preceding Register
	OptionalSymbolsComment string // final lines of the helper's documentation
	Overrides              []cmodel.Override
	ParamOverrides         map[string]map[int]string // C function name to zero-based parameter overrides
	TypedefChoice          map[string]string         // typedef name to alias spelling or "funcptr"
	CTypes                 map[string]string         // explicit normalized C-to-Go ABI mappings
	Defines                cmodel.DefineConfig
	Files                  []File
}

// File maps an embedded template name to a destination relative to the output root.
type File struct {
	Template string
	Path     string
}

type loweredParam struct{ GoName, GoType string }
type loweredFunction struct {
	CName, GoName, ReturnGoType string
	IsVariadic                  bool
	Params                      []loweredParam
}

type templateData struct {
	Config
	Functions         []loweredFunction
	VariadicFunctions []variadicFuncData
	Groups            []enumGroup
}

type variadicAritySlot struct {
	Arity int
	Args  []struct{} // len == Arity
}
type variadicFuncData struct {
	loweredFunction
	Arities []variadicAritySlot
}

// Generate renders the configured files for a parsed header without changing it.
func Generate(root string, hdr *cmodel.Header, cfg Config, logf func(string, ...any)) error {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	for _, file := range cfg.Files {
		if !filepath.IsLocal(file.Path) {
			return fmt.Errorf("non-local output path %q", file.Path)
		}
	}
	if err := validateOverrides(hdr, cfg, logf); err != nil {
		return err
	}
	// Separate regular functions from variadic functions with supported arities.
	var regular []loweredFunction
	var variadic []variadicFuncData
	defs, err := selectTypedefs(hdr.Typedefs, cfg.TypedefChoice)
	if err != nil {
		return err
	}
	for _, fn := range hdr.Functions {
		ovr := cmodel.LookupOverride(cfg.Overrides, fn.CName)
		if ovr != nil && ovr.Skip {
			continue
		}
		if fn.IsVariadic && (ovr == nil || len(ovr.Arities) == 0) {
			logf("skipping variadic %s: no arity override", fn.CName)
			continue
		}
		lowered, err := lowerABI(fn, defs, cfg)
		if err != nil {
			return err
		}
		if fn.IsVariadic {
			if err := validateVariadic(fn, lowered, defs); err != nil {
				return err
			}
		}
		if !fn.IsVariadic {
			regular = append(regular, lowered)
			continue
		}
		vd := variadicFuncData{loweredFunction: lowered}
		for _, arity := range ovr.Arities {
			vd.Arities = append(vd.Arities, variadicAritySlot{Arity: arity, Args: make([]struct{}, arity)})
		}
		variadic = append(variadic, vd)
	}
	logf("regular: %d, variadic: %d", len(regular), len(variadic))

	enumGroups := groupDefines(hdr.Defines, cfg, logf)
	logf("enum groups: %d", len(enumGroups))

	data := templateData{Config: cfg, Functions: regular, VariadicFunctions: variadic, Groups: enumGroups}
	for _, file := range cfg.Files {
		if err := emitFile(root, file.Path, file.Template, data, logf); err != nil {
			return err
		}
	}
	return nil
}

// enumGroup holds a named group of #define constants.
type enumGroup struct {
	Name    string
	Defines []cmodel.Define
}

// groupDefines groups #define constants by their prefix category.
func groupDefines(defines []cmodel.Define, cfg Config, logf func(string, ...any)) []enumGroup {
	// Build a map of prefix -> defines.
	// The spec controls grouping and filtering.
	groupMap := make(map[string][]cmodel.Define)

	for _, d := range lowerDefines(defines, cfg.Defines, logf) {
		cat := "Other"
		if cfg.DefineCategory != nil {
			cat = cfg.DefineCategory(d.CName)
		}
		groupMap[cat] = append(groupMap[cat], d)
	}

	// Sort category names for deterministic output.
	var cats []string
	for c := range groupMap {
		cats = append(cats, c)
	}
	sort.Strings(cats)

	var result []enumGroup
	for _, c := range cats {
		result = append(result, enumGroup{Name: c, Defines: groupMap[c]})
	}
	return result
}

// emitFile renders a template with data and writes the result to outPath.
func emitFile(root, relPath, tmplName string, data templateData, logf func(string, ...any)) error {
	out, err := emitTemplate(tmplName, data)
	if err != nil {
		return fmt.Errorf("emit %s: %w", relPath, err)
	}
	return writeFile(root, relPath, out, logf)
}

func writeFile(root, relPath, out string, logf func(string, ...any)) error {
	absPath := filepath.Join(root, relPath)
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(absPath), err)
	}
	if err := os.WriteFile(absPath, []byte(out), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", absPath, err)
	}
	logf("wrote %s (%d bytes)", relPath, len(out))
	return nil
}

// goKeywords contains Go keywords and predeclared identifiers that cannot
// be used as parameter names.
var goKeywords = map[string]bool{
	// Keywords.
	"break": true, "case": true, "chan": true, "const": true, "continue": true,
	"default": true, "defer": true, "else": true, "fallthrough": true, "for": true,
	"func": true, "go": true, "goto": true, "if": true, "import": true,
	"interface": true, "map": true, "package": true, "range": true, "return": true,
	"select": true, "struct": true, "switch": true, "type": true, "var": true,
	// Predeclared types that cause confusion as param names.
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"uintptr": true, "float32": true, "float64": true, "complex64": true, "complex128": true,
	"string": true, "bool": true, "byte": true, "rune": true, "error": true,
	"any": true, "comparable": true,
}

// sanitizeParams ensures all params have valid Go names and no duplicates.
func sanitizeParams(fn *loweredFunction) {
	// Assign synthetic names to unnamed params or params with keyword names.
	unnamed := 0
	for i := range fn.Params {
		name := fn.Params[i].GoName
		if name == "" || name == "_" || goKeywords[strings.ToLower(name)] || goKeywords[name] {
			fn.Params[i].GoName = fmt.Sprintf("arg%d", unnamed)
			unnamed++
		} else {
			// Lowercase the first letter for Go param convention.
			fn.Params[i].GoName = lowerFirst(fn.Params[i].GoName)
		}
	}

	// Reserve all original names before choosing suffixes.
	reserved := make(map[string]bool)
	for _, p := range fn.Params {
		reserved[p.GoName] = true
	}
	seen := make(map[string]bool)
	for i, p := range fn.Params {
		if !seen[p.GoName] {
			seen[p.GoName] = true
			continue
		}
		for n := 1; ; n++ {
			name := fmt.Sprintf("%s%d", p.GoName, n)
			if !reserved[name] {
				fn.Params[i].GoName = name
				reserved[name] = true
				break
			}
		}
	}
}

// lowerFirst lowercases the first character of a string.
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}
