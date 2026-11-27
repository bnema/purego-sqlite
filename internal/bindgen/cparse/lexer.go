package cparse

import "strings"

// literalEnd skips a quoted token, including escaped delimiters.
func literalEnd(s string, start int) int {
	for i := start + 1; i < len(s); i++ {
		if s[i] == s[start] {
			return i + 1
		}
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
	}
	return len(s)
}

// spliceLines implements C phase 2 and maps each surviving byte to its
// physical source line. Phase 3 comment masking preserves those offsets.
func spliceLines(src string) (string, []int) {
	var b strings.Builder
	lines := make([]int, 0, len(src))
	line := 1
	for i := 0; i < len(src); i++ {
		if strings.HasPrefix(src[i:], "\\\n") {
			i++
			line++
			continue
		}
		if strings.HasPrefix(src[i:], "\\\r\n") {
			i += 2
			line++
			continue
		}
		b.WriteByte(src[i])
		lines = append(lines, line)
		if src[i] == '\n' {
			line++
		}
	}
	return b.String(), lines
}

func stripComments(src string) string {
	out := []byte(src)
	mask := func(start, end int) {
		for i := start; i < end; i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	for i := 0; i < len(src); {
		switch {
		case src[i] == '"' || src[i] == '\'':
			i = literalEnd(src, i)
		case strings.HasPrefix(src[i:], "/*"):
			end := len(src)
			if n := strings.Index(src[i+2:], "*/"); n >= 0 {
				end = i + n + 4
			}
			mask(i, end)
			i = end
		case strings.HasPrefix(src[i:], "//"):
			end := len(src)
			if n := strings.IndexByte(src[i:], '\n'); n >= 0 {
				end = i + n
			}
			mask(i, end)
			i = end
		default:
			i++
		}
	}
	return string(out)
}

type logicalLine struct {
	text string
	line int
}

func joinLines(src string, physical []int, api string) []logicalLine {
	var result []logicalLine
	var current strings.Builder
	start := 0
	flush := func() {
		if current.Len() != 0 {
			result = append(result, logicalLine{current.String(), start})
			current.Reset()
		}
	}
	offset := 0
	for _, raw := range strings.Split(src, "\n") {
		base := offset
		offset += len(raw) + 1
		left := strings.TrimLeft(raw, " \t\r\v\f")
		base += len(raw) - len(left)
		text := strings.TrimSpace(left)
		if text == "" {
			continue
		}
		if strings.HasPrefix(text, "#") {
			flush()
			result = append(result, logicalLine{text, physical[base]})
			continue
		}
		// Recover from an unterminated declaration at the next API declaration.
		if word, _ := takeToken(text); api != "" && word == api {
			flush()
		}
		from := 0
		appendPart := func(end int) {
			rawPart := text[from:end]
			left := strings.TrimLeft(rawPart, " \t\r\v\f")
			part := strings.TrimSpace(left)
			if part == "" {
				return
			}
			if current.Len() == 0 {
				start = physical[base+from+len(rawPart)-len(left)]
			} else {
				current.WriteByte(' ')
			}
			current.WriteString(part)
		}
		for j := 0; j < len(text); j++ {
			switch text[j] {
			case '\'', '"':
				j = literalEnd(text, j) - 1
			case ';', '{', '}':
				appendPart(j + 1)
				flush()
				from = j + 1
			}
		}
		appendPart(len(text))
	}
	flush()
	return result
}

// parenthesized returns the contents of the first balanced group and its tail.
func parenthesized(s string) (body, tail string, ok bool) {
	if !strings.HasPrefix(s, "(") {
		return "", "", false
	}
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'', '"':
			i = literalEnd(s, i) - 1
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[1:i], s[i+1:], true
			}
		}
	}
	return "", "", false
}
