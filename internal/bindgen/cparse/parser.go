// Package cparse extracts exported functions and constants from C headers.
package cparse

import (
	"os"
	"regexp"
	"strings"
	"unicode"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

// Config describes the declarations and ABI of a library header.
type Config struct {
	APIMacro            string
	Markers             map[string]string   // marker macro to "deprecated", "experimental", or empty to strip only
	FunctionNamePattern string              // regexp for the full C name, without capture groups
	DefineNamePattern   string              // regexp for the full macro name, without capture groups
	CTypes              map[string]string   // normalized C types to Go types
	ScalarTypedefs      map[string]bool     // additional known unnamed parameter types
	Initialisms         map[string]bool     // uppercase tokens to preserve in Go names
	NameTransform       func(string) string // optional replacement for the default PascalCase transform
}

type parser struct {
	Config
	funcRE, defineRE *regexp.Regexp
}

// ParseFile reads the file at path then calls Parse.
func ParseFile(path string, cfg Config) (*cmodel.Header, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data, cfg), nil
}

// Parse extracts functions and defines from a C header. The configured name
// patterns must be valid regular expressions with no capturing groups.
func Parse(data []byte, cfg Config) *cmodel.Header {
	p := parser{
		Config: cfg,
		funcRE: regexp.MustCompile(`^([\w\s\*]+?)\s*(\*?)\s*(` + cfg.FunctionNamePattern + `)\s*\(([^)]*(?:\([^)]*\)[^)]*)*)\)\s*;$`),
		// Match simple tokens, parenthesized expressions and strings, not
		// function-like macros or backslash continuations.
		defineRE: regexp.MustCompile(`^#define\s+(` + cfg.DefineNamePattern + `)\s+(\(.*\)|"[^"]*"|[^\s(\\]+)`),
	}
	src := string(data)

	src = stripComments(src)
	lines := joinLines(src)

	h := &cmodel.Header{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		if td, ok := p.parseTypedef(line); ok {
			h.Typedefs = append(h.Typedefs, td)
			continue
		}

		// Try function
		if f, ok := p.parseFunction(line); ok {
			h.Functions = append(h.Functions, f)
			continue
		}

		// Try define
		if d, ok := p.parseDefine(line); ok {
			h.Defines = append(h.Defines, d)
		}
	}

	return h
}

// stripComments removes block /* */ and line // comments from src.
func stripComments(src string) string {
	// Remove block comments
	var b strings.Builder
	b.Grow(len(src))
	i := 0
	for i < len(src) {
		if i+1 < len(src) && src[i] == '/' && src[i+1] == '*' {
			// Find closing */
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				break
			}
			// Preserve newlines so line numbers stay roughly correct
			for _, c := range src[i : i+2+end+2] {
				if c == '\n' {
					b.WriteByte('\n')
				}
			}
			i = i + 2 + end + 2
			continue
		}
		if i+1 < len(src) && src[i] == '/' && src[i+1] == '/' {
			// Find end of line
			end := strings.IndexByte(src[i:], '\n')
			if end < 0 {
				break
			}
			i = i + end // keep the newline
			continue
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String()
}

// isCompleteLine reports whether a preprocessor or non-function line stands alone.
func isCompleteLine(s string) bool {
	// Preprocessor directives are always complete on their own line.
	if strings.HasPrefix(s, "#") {
		return true
	}
	return false
}

// joinLines collapses multi-line declarations into single lines.
// Lines ending with ; { } are statement terminators.
// Preprocessor lines (#define, #ifdef, etc.) always stand alone.
// Other lines that don't end with ; { } are continuations of the next line.
func joinLines(src string) []string {
	rawLines := strings.Split(src, "\n")
	var result []string
	var current strings.Builder

	flush := func() {
		if current.Len() > 0 {
			result = append(result, current.String())
			current.Reset()
		}
	}

	for _, line := range rawLines {
		trimmed := strings.TrimRight(line, " \t\r")
		stripped := strings.TrimSpace(trimmed)

		if stripped == "" {
			flush()
			continue
		}

		// Preprocessor directives always stand alone.
		if isCompleteLine(stripped) {
			flush()
			result = append(result, stripped)
			continue
		}

		if current.Len() > 0 {
			current.WriteByte(' ')
		}
		current.WriteString(stripped)

		last := stripped[len(stripped)-1]
		if last == ';' || last == '{' || last == '}' {
			flush()
		}
	}
	flush()
	return result
}

// parseFunction tries to parse an exported function declaration from a single line.
func (p parser) parseFunction(line string) (cmodel.Function, bool) {
	var deprecated, experimental bool
	if p.APIMacro != "" {
		api, rest := takeToken(line)
		if api != p.APIMacro {
			return cmodel.Function{}, false
		}
		line = rest
	}
	for {
		marker, rest := takeToken(line)
		flag, ok := p.Markers[marker]
		if !ok || marker == "" {
			break
		}
		deprecated = deprecated || flag == "deprecated"
		experimental = experimental || flag == "experimental"
		line = rest
	}

	m := p.funcRE.FindStringSubmatch(line)
	if m == nil {
		return cmodel.Function{}, false
	}

	// m[1] = base return type, m[2] = optional *, m[3] = C name, m[4] = params
	retC := strings.TrimSpace(m[1]) + m[2]
	cname := strings.TrimSpace(m[3])
	rawParams := strings.TrimSpace(m[4])

	params, isVariadic := p.parseParams(rawParams)

	return cmodel.Function{
		CName:        cname,
		GoName:       p.goName(cname),
		ReturnCType:  retC,
		ReturnGoType: p.mapType(retC),
		ReturnType:   parseType(retC),
		Deprecated:   deprecated,
		Experimental: experimental,
		Params:       params,
		IsVariadic:   isVariadic,
	}, true
}

// parseDefine tries to parse a #define constant.
func (p parser) parseDefine(line string) (cmodel.Define, bool) {
	if !strings.HasPrefix(line, "#define") {
		return cmodel.Define{}, false
	}

	m := p.defineRE.FindStringSubmatch(line)
	if m == nil {
		return cmodel.Define{}, false
	}

	return cmodel.Define{
		CName: m[1],
		Value: m[2],
	}, true
}

// parseParams splits a raw parameter string into cmodel.Param slices.
// It handles nested parens (callback function pointers) and detects variadic.
func (p parser) parseParams(raw string) ([]cmodel.Param, bool) {
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "void" {
		return nil, false
	}

	parts := splitParams(raw)
	isVariadic := false
	var params []cmodel.Param

	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if part == "..." {
			isVariadic = true
			continue
		}

		params = append(params, p.parseSingleParam(part))
	}

	return params, isVariadic
}

// splitParams splits a parameter list by commas, respecting nested parentheses.
func splitParams(s string) []string {
	var parts []string
	depth := 0
	start := 0
	for i, c := range s {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}

// parseSingleParam parses a single C parameter declaration into a cmodel.Param.
func (p parser) parseSingleParam(param string) cmodel.Param {
	param = strings.TrimSpace(param)

	// Detect callback function pointer: type (*name)(args) or just (*)(...)
	if name, sig, ok := p.parseFuncPtr(param); ok {
		// Keep the legacy generated parameter name for inline callbacks.
		return cmodel.Param{CName: name, CType: param, GoType: "unsafe.Pointer",
			Type: cmodel.Type{Kind: cmodel.TypeFuncPtr, Sig: sig}, Unnamed: name == ""}
	}

	// Normalize: collapse multiple spaces
	param = strings.Join(strings.Fields(param), " ")

	// Split into type and name
	// The name is the last word (if it's an identifier), otherwise anonymous
	ctype, cname := p.splitTypeAndName(param)

	goType := p.mapType(ctype)

	goN := ""
	if cname != "" {
		goN = p.goName(cname)
	}

	return cmodel.Param{
		CName:   cname,
		GoName:  goN,
		CType:   ctype,
		GoType:  goType,
		Type:    parseType(ctype),
		Unnamed: cname == "",
	}
}

// splitTypeAndName splits a C declaration like "const char *filename" into
// type "const char*" and name "filename". Returns empty name for anonymous params.
//
// Examples:
//
//	"const char *filename"  -> type="const char*", name="filename"
//	"foo_t*"              -> type="foo_t*",    name=""
//	"foo_t **ppDb"        -> type="foo_t**",   name="ppDb"
//	"int flags"             -> type="int",          name="flags"
//	"void *"                -> type="void*",        name=""
func (p parser) splitTypeAndName(s string) (ctype, name string) {
	s = strings.TrimSpace(s)

	words := strings.Fields(s)
	// A single token must be the type, including opaque typedefs. A
	// complete known type can also contain several tokens (unsigned int).
	_, knownType := p.CTypes[normalizeType(s)]
	if len(words) <= 1 || knownType || parseType(s).Kind == cmodel.TypeScalar || p.ScalarTypedefs[normalizeType(s)] {
		return s, ""
	}

	last := words[len(words)-1]

	// Strip leading stars from the last word to find the identifier part.
	namePart := strings.TrimLeft(last, "*")

	if namePart != "" && (namePart[0] == '_' || unicode.IsLetter(rune(namePart[0]))) {
		// Check that namePart does NOT itself end with '*' (e.g. "foo_t*" where
		// the star trails the type-name token). If it does, treat as anonymous.
		if !strings.Contains(namePart, "*") {
			// Leading stars were on the name token (pointer-to-name syntax)
			starsOnName := len(last) - len(namePart)
			typeWords := words[:len(words)-1]
			typePart := strings.Join(typeWords, " ")
			if starsOnName > 0 {
				typePart += strings.Repeat("*", starsOnName)
			}
			return typePart, namePart
		}
	}

	// Anonymous param (e.g. "foo_t*", "void *", "int"): the whole thing is the type.
	return s, ""
}

func normalizeType(ctype string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(ctype), " "), " *", "*")
}

// mapType maps a C type string to a Go type string.
func (p parser) mapType(ctype string) string {
	ctype = normalizeType(ctype)
	if goType, ok := p.CTypes[ctype]; ok {
		return goType
	}

	// Any pointer type -> unsafe.Pointer
	if strings.Contains(ctype, "*") {
		return "unsafe.Pointer"
	}

	// Unknown non-pointer
	return "uintptr"
}

// goName converts a C identifier using the configured transform or PascalCase.
func (p parser) goName(name string) string {
	if p.NameTransform != nil {
		return p.NameTransform(name)
	}
	// Replace dots and hyphens with underscores
	name = strings.NewReplacer(".", "_", "-", "_").Replace(name)

	parts := strings.Split(name, "_")
	var b strings.Builder
	for _, token := range parts {
		if token == "" {
			continue
		}
		b.WriteString(p.titleToken(token))
	}
	return b.String()
}

// titleToken converts a single token to title case, with special cases.
func (p parser) titleToken(token string) string {
	upper := strings.ToUpper(token)
	if p.Initialisms[upper] {
		return upper
	}
	// Uppercase the first rune and preserve the rest.
	if len(token) == 0 {
		return token
	}
	runes := []rune(token)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}
