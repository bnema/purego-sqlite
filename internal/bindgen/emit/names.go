package emit

import (
	"strings"
	"unicode"
)

// goName converts a C identifier using the configured transform or PascalCase.
func (p Config) goName(name string) string {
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
func (p Config) titleToken(token string) string {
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
