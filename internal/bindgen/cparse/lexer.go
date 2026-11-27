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

func stripComments(src string) string {
	var b strings.Builder
	for i := 0; i < len(src); {
		switch {
		case src[i] == '"' || src[i] == '\'':
			end := literalEnd(src, i)
			b.WriteString(src[i:end])
			i = end
		case strings.HasPrefix(src[i:], "/*"):
			end := len(src)
			if n := strings.Index(src[i+2:], "*/"); n >= 0 {
				end = i + 2 + n + 2
			}
			b.WriteByte(' ')
			b.WriteString(strings.Repeat("\n", strings.Count(src[i:end], "\n")))
			i = end
		case strings.HasPrefix(src[i:], "//"):
			if n := strings.IndexByte(src[i:], '\n'); n >= 0 {
				i += n
			} else {
				i = len(src)
			}
		default:
			b.WriteByte(src[i])
			i++
		}
	}
	return b.String()
}

type logicalLine struct {
	text string
	line int
}

func joinLines(src string, api string) []logicalLine {
	var result []logicalLine
	var current strings.Builder
	start := 0
	flush := func() {
		if current.Len() != 0 {
			result = append(result, logicalLine{current.String(), start})
			current.Reset()
		}
	}
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		text := strings.TrimSpace(lines[i])
		if text == "" {
			continue
		}
		if strings.HasPrefix(text, "#") {
			flush()
			line := i + 1
			for strings.HasSuffix(text, `\`) && i+1 < len(lines) {
				i++
				text = strings.TrimSuffix(text, `\`) + strings.TrimRight(lines[i], "\r")
			}
			result = append(result, logicalLine{strings.TrimSpace(text), line})
			continue
		}
		// Recover from an unterminated declaration at the next API declaration.
		if word, _ := takeToken(text); api != "" && word == api {
			flush()
		}
		from := 0
		appendPart := func(part string) {
			part = strings.TrimSpace(part)
			if part == "" {
				return
			}
			if current.Len() == 0 {
				start = i + 1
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
				appendPart(text[from : j+1])
				flush()
				from = j + 1
			}
		}
		appendPart(text[from:])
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
