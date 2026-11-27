package emit

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

// Config describes generated source and selection of bindings.
type Config struct {
	PackageName            string
	GeneratorName          string
	PuregoImportPath       string // import must declare package purego
	RegisterComment        string // complete comment preceding Register
	OptionalSymbolsComment string // final lines of the helper's documentation
	Overrides              []cmodel.Override
	Defines                cmodel.DefineConfig
	Files                  []File
}

// File maps an embedded template name to a destination relative to the output root.
type File struct {
	Template string
	Path     string
}

type templateData struct {
	Config
	Functions         []cmodel.Function
	VariadicFunctions []variadicFuncData
	Groups            []enumGroup
}

type variadicAritySlot struct {
	Arity int
	Args  []struct{} // len == Arity
}
type variadicFuncData struct {
	cmodel.Function
	Arities []variadicAritySlot
}

// Generate renders the configured files for a parsed header without changing it.
func Generate(root string, hdr *cmodel.Header, cfg Config, logf func(string, ...any)) error {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	// Separate regular functions from variadic functions with supported arities.
	var regular []cmodel.Function
	var variadic []variadicFuncData
	callbacks := callbackTypes(hdr.Typedefs)
	for _, fn := range hdr.Functions {
		fn.Params = slices.Clone(fn.Params)
		lowerABI(&fn, callbacks)
		sanitizeParams(&fn)
		ovr := cmodel.LookupOverride(cfg.Overrides, fn.CName)
		if ovr != nil && ovr.Skip {
			continue
		}
		if !fn.IsVariadic {
			regular = append(regular, fn)
			continue
		}
		if ovr == nil || len(ovr.Arities) == 0 {
			logf("skipping variadic %s: no arity override", fn.CName)
			continue
		}
		vd := variadicFuncData{Function: fn}
		for _, arity := range ovr.Arities {
			vd.Arities = append(vd.Arities, variadicAritySlot{Arity: arity, Args: make([]struct{}, arity)})
		}
		variadic = append(variadic, vd)
	}
	logf("regular: %d, variadic: %d", len(regular), len(variadic))

	enumGroups := groupDefines(hdr.Defines, cfg.Defines)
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
func groupDefines(defines []cmodel.Define, cfg cmodel.DefineConfig) []enumGroup {
	// Build a map of prefix -> defines.
	// The spec controls grouping and filtering.
	groupMap := make(map[string][]cmodel.Define)

	for _, d := range defines {
		if d.Value == "" || (cfg.SkipValue != nil && cfg.SkipValue(d.Value)) {
			continue
		}
		cat := cfg.Category(d.CName)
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
func sanitizeParams(fn *cmodel.Function) {
	// Assign synthetic names to unnamed params or params with keyword names.
	unnamed := 0
	for i := range fn.Params {
		name := fn.Params[i].GoName
		if name == "" || goKeywords[strings.ToLower(name)] || goKeywords[name] {
			fn.Params[i].GoName = fmt.Sprintf("arg%d", unnamed)
			unnamed++
		} else {
			// Lowercase the first letter for Go param convention.
			fn.Params[i].GoName = lowerFirst(fn.Params[i].GoName)
		}
	}

	// Deduplicate param names by appending a numeric suffix.
	seen := make(map[string]int)
	for i := range fn.Params {
		name := fn.Params[i].GoName
		if count, ok := seen[name]; ok {
			fn.Params[i].GoName = fmt.Sprintf("%s%d", name, count)
			seen[name] = count + 1
		} else {
			seen[name] = 1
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
