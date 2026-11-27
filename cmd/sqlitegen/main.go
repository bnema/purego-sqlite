// Command sqlitegen generates Go bindings for sqlite3.h using purego.
package main

import (
	_ "embed"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"bnema.dev/purego-sqlite/cmd/sqlitegen/internal/emitter"
	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/cparse"
)

//go:embed sqlite3.h
var defaultHeader []byte

func main() {
	header := flag.String("header", os.Getenv("SQLITE_HEADER"), "path to sqlite3.h (defaults to SQLITE_HEADER or the embedded header)")
	outputDir := flag.String("output-dir", ".", "project root directory")
	flag.Parse()

	log.SetFlags(0)
	log.SetPrefix("sqlitegen: ")

	if err := run(*header, *outputDir); err != nil {
		log.Fatal(err)
	}
}

func run(header, outDir string) error {
	data := defaultHeader
	if header != "" {
		var err error
		data, err = os.ReadFile(header)
		if err != nil {
			return fmt.Errorf("read header %s: %w", header, err)
		}
	}
	hdr := cparse.Parse(data, parseConfig)
	log.Printf("parsed %d functions, %d defines", len(hdr.Functions), len(hdr.Defines))

	// Sanitize parameter names (assign synthetic names to anonymous params,
	//    deduplicate, lowercase first letter for Go conventions).
	for i := range hdr.Functions {
		sanitizeParams(&hdr.Functions[i])
	}

	type variadicAritySlot struct {
		Arity int
		Args  []struct{} // len == Arity
	}
	type variadicFuncData struct {
		cmodel.Function
		Arities []variadicAritySlot
	}
	// Separate regular functions from variadic functions with supported arities.
	var regular []cmodel.Function
	var variadic []variadicFuncData
	for _, fn := range hdr.Functions {
		ovr := cmodel.LookupOverride(functionOverrides, fn.CName)
		if ovr != nil && ovr.Skip {
			continue
		}
		if !fn.IsVariadic {
			regular = append(regular, fn)
			continue
		}
		if ovr == nil || len(ovr.Arities) == 0 {
			log.Printf("skipping variadic %s: no arity override", fn.CName)
			continue
		}
		vd := variadicFuncData{Function: fn}
		for _, arity := range ovr.Arities {
			vd.Arities = append(vd.Arities, variadicAritySlot{Arity: arity, Args: make([]struct{}, arity)})
		}
		variadic = append(variadic, vd)
	}
	log.Printf("regular: %d, variadic: %d", len(regular), len(variadic))

	enumGroups := groupDefines(hdr.Defines)
	log.Printf("enum groups: %d", len(enumGroups))

	// Emit generated files.

	// -- internal/capi/functions_gen.go
	if err := emitFile(outDir, "internal/capi/functions_gen.go", "functions.tmpl", struct {
		Functions []cmodel.Function
	}{Functions: regular}); err != nil {
		return err
	}

	// -- internal/capi/enums_gen.go
	if err := emitFile(outDir, "internal/capi/enums_gen.go", "enums.tmpl", struct {
		Groups []enumGroup
	}{Groups: enumGroups}); err != nil {
		return err
	}

	// -- internal/capi/variadic_gen.go
	if err := emitFile(outDir, "internal/capi/variadic_gen.go", "variadic.tmpl", struct {
		Functions []variadicFuncData
	}{Functions: variadic}); err != nil {
		return err
	}

	// -- internal/capi/register_gen.go
	if err := emitFile(outDir, "internal/capi/register_gen.go", "register.tmpl", struct {
		Functions         []cmodel.Function
		VariadicFunctions []variadicFuncData
	}{Functions: regular, VariadicFunctions: variadic}); err != nil {
		return err
	}

	log.Println("done")
	return nil
}

// enumGroup holds a named group of #define constants.
type enumGroup struct {
	Name    string
	Defines []cmodel.Define
}

// groupDefines groups #define constants by their prefix category.
func groupDefines(defines []cmodel.Define) []enumGroup {
	// Build a map of prefix -> defines.
	// The spec controls grouping and filtering.
	groupMap := make(map[string][]cmodel.Define)

	for _, d := range defines {
		if d.Value == "" || defineConfig.SkipValue(d.Value) {
			continue
		}
		cat := defineConfig.Category(d.CName)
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
func emitFile(root, relPath, tmplName string, data any) error {
	out, err := emitter.EmitTemplate(tmplName, data)
	if err != nil {
		return fmt.Errorf("emit %s: %w", relPath, err)
	}
	return writeFile(root, relPath, out)
}

func writeFile(root, relPath, out string) error {
	absPath := filepath.Join(root, relPath)
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(absPath), err)
	}
	if err := os.WriteFile(absPath, []byte(out), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", absPath, err)
	}
	log.Printf("wrote %s (%d bytes)", relPath, len(out))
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
