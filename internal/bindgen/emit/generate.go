package emit

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/naming"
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
	ReturnOverrides        map[string]ReturnOverride        // C function name to result override
	ParamOverrides         map[string]map[int]ParamOverride // C function name to zero-based parameter overrides
	TypedefChoice          map[string]string                // typedef name to alias spelling or "funcptr"
	CTypes                 map[string]string                // explicit normalized C-to-Go ABI mappings
	Defines                cmodel.DefineConfig
	Files                  []File
}

// ParamOverride pins the declared C type before replacing its Go ABI mapping.
type ParamOverride struct{ From, To string }

// ReturnOverride pins the declared C result before replacing its Go ABI mapping.
type ReturnOverride struct{ From, To string }

// File maps an embedded template name to a destination relative to the output root.
type File struct {
	Template string
	Path     string
}

type loweredParam struct{ GoName, GoType, CType string }
type loweredFunction struct {
	CName, GoName, ReturnGoType string
	Doc                         string // callback role, e.g. "parameter 6 (xStep) of foo_create"
	IsVariadic                  bool
	Params                      []loweredParam
}

type templateData struct {
	Config
	Functions         []loweredFunction
	Callbacks         []loweredFunction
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

// Outputs collects rendered files without creating or modifying destinations.
type Outputs map[string]string

func (o Outputs) Add(path, text string) error {
	if !filepath.IsLocal(path) {
		return fmt.Errorf("non-local output path %q", path)
	}
	path = filepath.Clean(path)
	if _, exists := o[path]; exists {
		return fmt.Errorf("duplicate output path %q", path)
	}
	o[path] = text
	return nil
}
func (o Outputs) Write(root string, logf func(string, ...any)) error {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	for _, p := range slices.Sorted(maps.Keys(o)) {
		if err := writeFile(root, p, o[p], logf); err != nil {
			return err
		}
	}
	return nil
}

// RawPlan is the single lowered inventory shared by all renderers.
type RawPlan struct {
	data      templateData
	defs      cmodel.Typedefs
	functions map[string]loweredFunction
	constants map[string]constant.Value
}

func Generate(root string, hdr *cmodel.Header, cfg Config, logf func(string, ...any)) error {
	plan, err := PlanRaw(hdr, cfg, logf)
	if err != nil {
		return err
	}
	outputs := Outputs{}
	if err := plan.Render(outputs); err != nil {
		return err
	}
	return outputs.Write(root, logf)
}

func PlanRaw(hdr *cmodel.Header, cfg Config, logf func(string, ...any)) (*RawPlan, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	for _, file := range cfg.Files {
		if !filepath.IsLocal(file.Path) {
			return nil, fmt.Errorf("non-local output path %q", file.Path)
		}
	}
	if err := validateOverrides(hdr, cfg, logf); err != nil {
		return nil, err
	}
	// Separate regular functions from variadic functions with supported arities.
	var regular, callbacks []loweredFunction
	var variadic []variadicFuncData
	defs, err := cmodel.SelectTypedefs(hdr.Typedefs, cfg.TypedefChoice)
	if err != nil {
		return nil, err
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
			return nil, err
		}
		types, err := lowerCallbacks(fn, lowered.GoName, defs, cfg)
		if err != nil {
			return nil, err
		}
		callbacks = append(callbacks, types...)
		if fn.IsVariadic {
			if err := validateVariadic(fn, lowered, defs); err != nil {
				return nil, err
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

	plan := &RawPlan{data: templateData{Config: cfg, Functions: regular, Callbacks: callbacks, VariadicFunctions: variadic, Groups: enumGroups}, defs: defs, functions: map[string]loweredFunction{}, constants: map[string]constant.Value{}}
	names := map[string]bool{"Register": true, "tryRegisterLibFunc": true}
	reserve := func(name string) error {
		if names[name] {
			return fmt.Errorf("raw package: duplicate name %s", name)
		}
		names[name] = true
		return nil
	}
	for _, f := range regular {
		if err := reserve(f.GoName); err != nil {
			return nil, err
		}
		plan.functions[f.CName] = f
	}
	for _, f := range variadic {
		if err := reserve(f.GoName + "Addr"); err != nil {
			return nil, err
		}
		for _, a := range f.Arities {
			if err := reserve(fmt.Sprintf("%s%d", f.GoName, a.Arity)); err != nil {
				return nil, err
			}
		}
	}
	for _, cb := range callbacks {
		if err := reserve(cb.GoName); err != nil {
			return nil, err
		}
	}
	// Evaluate the already lowered constants in their original declaration order.
	allowed := map[string]cmodel.Define{}
	for _, g := range enumGroups {
		for _, d := range g.Defines {
			allowed[d.CName] = d
		}
	}
	pkg := types.NewPackage("constants", "constants")
	for _, original := range hdr.Defines {
		d, ok := allowed[original.CName]
		if !ok {
			continue
		}
		delete(allowed, d.CName)
		if err := reserve(d.CName); err != nil {
			return nil, err
		}
		tv, err := types.Eval(token.NewFileSet(), pkg, token.NoPos, d.Value)
		if err != nil {
			return nil, fmt.Errorf("constant %s: %w", d.CName, err)
		}
		pkg.Scope().Insert(types.NewConst(token.NoPos, pkg, d.CName, tv.Type, tv.Value))
		plan.constants[d.CName] = tv.Value
	}
	return plan, nil
}

func (p *RawPlan) Render(outputs Outputs) error {
	for _, file := range p.data.Files {
		text, err := emitTemplate(file.Template, p.data)
		if err != nil {
			return fmt.Errorf("emit %s: %w", file.Path, err)
		}
		if err := outputs.Add(file.Path, text); err != nil {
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
			fn.Params[i].GoName = naming.LowerFirst(fn.Params[i].GoName)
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
