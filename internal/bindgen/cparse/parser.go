// Package cparse extracts exported functions and constants from C headers.
package cparse

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

// Config describes the declarations and ABI of a library header.
type Config struct {
	APIMacro            string
	CallConvMacros      []string            // optional macros before the star in callback declarators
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
	functionName, defineName *regexp.Regexp
}

// Diagnostic describes unsupported syntax at a physical header line.
type Diagnostic struct {
	Line   int
	Text   string
	Reason string
}

// Result contains the parsed IR and declarations the parser could not represent.
type Result struct {
	*cmodel.Header
	Unsupported []Diagnostic
}

// ParseFile reads the file at path then calls Parse.
func ParseFile(path string, cfg Config) (*Result, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data, cfg), nil
}

// Parse extracts declarations matching the configured name patterns from a C header.
func Parse(data []byte, cfg Config) *Result {
	p := parser{Config: cfg,
		functionName: regexp.MustCompile(`^(?:` + cfg.FunctionNamePattern + `)$`),
		defineName:   regexp.MustCompile(`^(?:` + cfg.DefineNamePattern + `)$`),
	}
	result := &Result{Header: &cmodel.Header{}}
	for _, line := range joinLines(stripComments(string(data)), cfg.APIMacro) {
		word, rest := takeToken(line.text)
		if word == "typedef" {
			if td, ok := p.parseTypedef(rest); ok {
				result.Typedefs = append(result.Typedefs, td)
			}
			continue
		}
		if strings.HasPrefix(line.text, "#") {
			if d, ok := p.parseDefine(line.text); ok {
				result.Defines = append(result.Defines, d)
			}
			continue
		}
		if cfg.APIMacro != "" && word != cfg.APIMacro {
			continue
		}
		decl := line.text
		if cfg.APIMacro != "" {
			decl = rest
		}
		f, err := p.parseFunction(decl)
		if err != nil {
			if cfg.APIMacro != "" {
				result.Unsupported = append(result.Unsupported, Diagnostic{line.line, line.text, err.Error()})
			}
		} else if f.CName != "" {
			result.Functions = append(result.Functions, f)
		}
	}
	return result
}

// parseFunction tries to parse an exported function declaration from a single line.
func (p parser) parseFunction(line string) (cmodel.Function, error) {
	var deprecated, experimental bool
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

	prefix, args, ok := strings.Cut(line, "(")
	if !ok {
		if strings.HasSuffix(line, ";") {
			return cmodel.Function{}, fmt.Errorf("exported variable (unsupported)")
		}
		return cmodel.Function{}, fmt.Errorf("expected function declaration")
	}
	retC, cname, ok := p.splitDeclarator(prefix)
	if !ok || cname == "" {
		return cmodel.Function{}, fmt.Errorf("unsupported return declarator")
	}
	if !p.functionName.MatchString(cname) {
		return cmodel.Function{}, nil
	}
	rawParams, tail, ok := parenthesized("(" + args)
	if !ok || strings.TrimSpace(tail) != ";" {
		return cmodel.Function{}, fmt.Errorf("expected balanced parameter list followed by semicolon")
	}
	params, isVariadic, err := p.parseParams(rawParams)
	if err != nil {
		return cmodel.Function{}, err
	}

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
	}, nil
}

// parseDefine tries to parse a #define constant.
func (p parser) parseDefine(line string) (cmodel.Define, bool) {
	directive, rest := takeToken(strings.TrimSpace(strings.TrimPrefix(line, "#")))
	name, value := takeToken(rest)
	if directive != "define" || !identifier.MatchString(name) || !p.defineName.MatchString(name) {
		return cmodel.Define{}, false
	}
	return cmodel.Define{CName: name, Value: value}, true
}

func (p parser) parseParams(raw string) ([]cmodel.Param, bool, error) {
	if raw = strings.TrimSpace(raw); raw == "" || raw == "void" {
		return nil, false, nil
	}
	parts := splitParams(raw)
	var params []cmodel.Param
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if part == "..." && i == len(parts)-1 {
			return params, true, nil
		}
		param, ok := p.parseSingleParam(part)
		if !ok {
			return nil, false, fmt.Errorf("unsupported parameter declarator %q", part)
		}
		params = append(params, param)
	}
	return params, false, nil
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
func (p parser) parseSingleParam(param string) (cmodel.Param, bool) {
	if name, typ, ok := p.parseFuncPtr(param); ok {
		// Keep the legacy generated parameter name for inline callbacks.
		return cmodel.Param{CName: name, CType: param, GoType: "unsafe.Pointer", Type: typ, Unnamed: name == ""}, true
	}
	ctype, cname, ok := p.splitDeclarator(param)
	if !ok {
		return cmodel.Param{}, false
	}
	goName := ""
	if cname != "" {
		goName = p.goName(cname)
	}
	return cmodel.Param{CName: cname, GoName: goName, CType: ctype,
		GoType: p.mapType(ctype), Type: parseType(ctype), Unnamed: cname == ""}, true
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
