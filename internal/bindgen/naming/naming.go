// Package naming converts C identifiers to Go identifiers.
package naming

import (
	"strings"
	"unicode"
)

// Pascal converts a C identifier to PascalCase. Tokens are separated by
// underscores, dots, or hyphens; tokens listed in initialisms (upper case
// keys) are fully upper-cased.
func Pascal(name string, initialisms map[string]bool) string {
	name = strings.NewReplacer(".", "_", "-", "_").Replace(name)
	var b strings.Builder
	for _, token := range strings.Split(name, "_") {
		if token == "" {
			continue
		}
		b.WriteString(Title(token, initialisms))
	}
	return b.String()
}

// Title upper-cases an initialism or the first rune of token.
func Title(token string, initialisms map[string]bool) string {
	upper := strings.ToUpper(token)
	if initialisms[upper] {
		return upper
	}
	if token == "" {
		return token
	}
	runes := []rune(token)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

// LowerFirst lower-cases the first rune of s.
func LowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// LowerCamel converts a C identifier to lowerCamelCase: the first
// underscore-separated token keeps its spelling with a lower-case first rune,
// later tokens are title-cased. Initialisms are not expanded, so "id" stays
// "id" rather than becoming "iD".
func LowerCamel(name string) string {
	var b strings.Builder
	for i, token := range strings.Split(name, "_") {
		if token == "" {
			continue
		}
		if i == 0 || b.Len() == 0 {
			b.WriteString(LowerFirst(token))
			continue
		}
		b.WriteString(Title(token, nil))
	}
	return b.String()
}
