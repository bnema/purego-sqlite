package cparse

import (
	"regexp"
	"slices"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

var declaratorToken = regexp.MustCompile(`[A-Za-z_][A-Za-z_0-9]*|\*|\S`)
var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z_0-9]*$`)

// splitDeclarator recognizes a base type, pointer levels with qualifiers, and
// an optional name. Keep legacy spacing in the type string for existing users.
func (p parser) splitDeclarator(s string) (typ, name string, ok bool) {
	s = strings.Join(strings.Fields(s), " ")
	spans := declaratorToken.FindAllStringIndex(s, -1)
	if len(spans) == 0 {
		return "", "", false
	}
	tok := func(i int) string { return s[spans[i][0]:spans[i][1]] }
	baseEnd := 0
	for baseEnd < len(spans) && identifier.MatchString(tok(baseEnd)) {
		baseEnd++
	}
	if baseEnd == 0 {
		return "", "", false
	}
	validBase := func(base string) bool {
		if p.ScalarTypedefs[canonicalPointerSpacing(base)] {
			return true
		}
		t := parseType(base)
		if t.Kind != cmodel.TypeNamed {
			return true
		}
		words := strings.Fields(t.Name)
		return len(words) == 1 || (len(words) == 2 && slices.Contains([]string{"struct", "union", "enum"}, words[0]))
	}
	if baseEnd == len(spans) {
		if validBase(s) {
			return s, "", true
		}
		last := baseEnd - 1
		base := strings.TrimSpace(s[:spans[last][0]])
		if validBase(base) {
			return base, tok(last), true
		}
		return "", "", false
	}
	if !validBase(strings.TrimSpace(s[:spans[baseEnd][0]])) {
		return "", "", false
	}
	i := baseEnd
	for i < len(spans) && tok(i) == "*" {
		i++
		for i < len(spans) && (tok(i) == "const" || tok(i) == "restrict" || tok(i) == "volatile") {
			i++
		}
	}
	if i == len(spans) {
		return s, "", true
	}
	if i == len(spans)-1 && identifier.MatchString(tok(i)) {
		return canonicalPointerSpacing(s[:spans[i][0]]), tok(i), true
	}
	return "", "", false
}

func takeToken(s string) (word, rest string) {
	i := strings.IndexAny(s, " \t\r\n")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}

func parseType(s string) cmodel.Type {
	base, stars, pointer := strings.Cut(s, "*")
	t := qualifiedType(cmodel.TypeNamed, base)
	switch t.Name {
	case "void":
		t.Kind = cmodel.TypeVoid
	default:
		// Builtin arithmetic type spellings consist solely of these tokens.
		words := strings.Fields(t.Name)
		scalar := len(words) != 0
		for _, word := range words {
			switch word {
			case "char", "short", "int", "long", "signed", "unsigned", "float", "double", "_Bool":
			default:
				scalar = false
			}
		}
		if scalar {
			t.Kind = cmodel.TypeScalar
		}
	}
	if pointer {
		for _, qual := range strings.Split(stars, "*") {
			elem := t
			t = qualifiedType(cmodel.TypePointer, qual)
			t.Elem = &elem
		}
	}
	return t
}

func qualifiedType(kind cmodel.TypeKind, s string) cmodel.Type {
	t := cmodel.Type{Kind: kind}
	var words []string
	for _, word := range strings.Fields(s) {
		if word == "const" {
			t.Const = true
		} else if kind != cmodel.TypePointer && word != "volatile" && word != "restrict" {
			words = append(words, word)
		}
	}
	t.Name = strings.Join(words, " ")
	return t
}

func (p parser) parseFuncPtr(s string) (string, cmodel.Type, bool) {
	ret, _, found := strings.Cut(s, "(")
	if !found {
		return "", cmodel.Type{}, false
	}
	retType, retName, ok := p.splitDeclarator(ret)
	if !ok || retName != "" {
		return "", cmodel.Type{}, false
	}
	decl, tail, ok := parenthesized(s[len(ret):])
	if !ok {
		return "", cmodel.Type{}, false
	}
	words := declaratorToken.FindAllString(decl, -1)
	var conventions []string
	for len(words) > 0 && slices.Contains(p.CallConvMacros, words[0]) {
		conventions = append(conventions, words[0])
		words = words[1:]
	}
	if len(words) == 0 || words[0] != "*" {
		return "", cmodel.Type{}, false
	}
	words = words[1:]
	typ := cmodel.Type{Kind: cmodel.TypeFuncPtr}
	for len(words) > 0 && words[0] == "const" {
		typ.Const = true
		words = words[1:]
	}
	name := ""
	if len(words) == 1 && identifier.MatchString(words[0]) {
		name = words[0]
	} else if len(words) != 0 {
		return "", cmodel.Type{}, false
	}
	raw, tail, ok := parenthesized(strings.TrimSpace(tail))
	if !ok || strings.TrimSpace(tail) != "" {
		return "", cmodel.Type{}, false
	}
	params, variadic, err := p.parseParams(raw)
	if err != nil {
		return "", cmodel.Type{}, false
	}
	typ.Sig = &cmodel.FuncSig{CallConv: strings.Join(conventions, " "), ReturnType: parseType(retType), Params: params, IsVariadic: variadic}
	return name, typ, true
}

func (p parser) parseTypedef(decl string) (cmodel.Typedef, bool) {
	decl, ok := strings.CutSuffix(decl, ";")
	if !ok {
		return cmodel.Typedef{}, false
	}
	decl = strings.TrimSpace(decl)
	if name, typ, ok := p.parseFuncPtr(decl); ok && name != "" {
		return cmodel.Typedef{Name: name, Kind: cmodel.TypedefFuncPtr, Sig: typ.Sig}, true
	}
	typ, name, ok := p.splitDeclarator(decl)
	if !ok || name == "" {
		return cmodel.Typedef{}, false
	}
	base, _ := takeToken(typ)
	switch base {
	case "struct", "union", "enum":
		return cmodel.Typedef{}, false
	}
	return cmodel.Typedef{Name: name, Kind: cmodel.TypedefAlias, Type: parseType(typ)}, true
}

func canonicalPointerSpacing(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), " *", "*")
}
