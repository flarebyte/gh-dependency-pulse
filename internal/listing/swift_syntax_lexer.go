package listing

import (
	"strings"
	"unicode/utf8"
)

type swiftToken struct {
	kind        byte
	text        string
	end         int
	start, stop int // source byte offsets, independent of the matching token index
}

func lexSwiftManifest(source string) ([]swiftToken, error) {
	if !utf8.ValidString(source) {
		return nil, errInvalidSwiftManifest
	}
	var tokens []swiftToken
	var stack []int
	prefix := len(source) - len(strings.TrimPrefix(source, "\uFEFF"))
	for i := prefix; i < len(source); {
		if source[i] == ' ' || source[i] == '\t' || source[i] == '\r' || source[i] == '\n' {
			i++
			continue
		}
		if end, matched := swiftComment(source, i); matched {
			if end < 0 {
				return nil, errInvalidSwiftManifest
			}
			i = end
			continue
		}
		if len(tokens) >= 200000 {
			return nil, errInvalidSwiftManifest
		}
		kind, start := source[i], i
		hashes := i
		for hashes < len(source) && source[hashes] == '#' {
			hashes++
			if hashes-i > 64 {
				return nil, errInvalidSwiftManifest
			}
		}
		if hashes < len(source) && source[hashes] == '"' {
			value, end, literal := swiftString(source, start, hashes, 0)
			if end < 0 {
				return nil, errInvalidSwiftManifest
			}
			kind := byte('x')
			if literal {
				kind = 's'
			}
			tokens = append(tokens, swiftToken{kind: kind, text: value, start: start, stop: end})
			i = end
			continue
		}
		if hashes < len(source) && source[hashes] == '/' && (hashes != i || swiftRegexContext(tokens)) {
			end := swiftRegex(source, hashes+1, hashes-i)
			if end < 0 {
				return nil, errInvalidSwiftManifest
			}
			tokens = append(tokens, swiftToken{kind: 'x', start: start, stop: end})
			i = end
			continue
		}
		i++
		switch kind {
		case '(', '[', '{':
			if len(stack) == 256 {
				return nil, errInvalidSwiftManifest
			}
			stack = append(stack, len(tokens))
		case ')', ']', '}':
			if len(stack) == 0 {
				return nil, errInvalidSwiftManifest
			}
			open := stack[len(stack)-1]
			if !swiftPair(tokens[open].kind, kind) {
				return nil, errInvalidSwiftManifest
			}
			tokens[open].end = len(tokens)
			stack = stack[:len(stack)-1]
		case '.':
			if strings.HasPrefix(source[start:], "...") || strings.HasPrefix(source[start:], "..<") {
				tokens = append(tokens, swiftToken{kind: 'o', text: source[start : start+3], start: start, stop: start + 3})
				i = start + 3
				continue
			}
		default:
			if kind == '#' || swiftIdentifierByte(kind) {
				for i < len(source) && swiftIdentifierByte(source[i]) {
					i++
				}
				tokens = append(tokens, swiftToken{kind: 'i', text: source[start:i], start: start, stop: i})
				continue
			}
		}
		tokens = append(tokens, swiftToken{kind: kind, start: start, stop: i})
	}
	if len(stack) != 0 {
		return nil, errInvalidSwiftManifest
	}
	return tokens, nil
}

func swiftPair(open, close byte) bool {
	return open == '(' && close == ')' || open == '[' && close == ']' || open == '{' && close == '}'
}

func swiftIdentifierByte(b byte) bool {
	return b >= 128 || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_'
}

func swiftComment(source string, start int) (int, bool) {
	if strings.HasPrefix(source[start:], "//") {
		if next := strings.IndexByte(source[start:], '\n'); next >= 0 {
			return start + next, true
		}
		return len(source), true
	}
	if !strings.HasPrefix(source[start:], "/*") {
		return start, false
	}
	depth := 1
	for i := start + 2; i+1 < len(source); i++ {
		switch source[i : i+2] {
		case "/*":
			depth++
			i++
		case "*/":
			depth--
			i++
			if depth == 0 {
				return i + 1, true
			}
		}
	}
	return -1, true
}

func swiftString(source string, start, quote, depth int) (string, int, bool) {
	if depth >= 32 {
		return "", -1, false
	}
	width := 1
	if strings.HasPrefix(source[quote:], "\"\"\"") {
		width = 3
	}
	delimiter := source[quote:quote+width] + source[start:quote]
	escape := "\\" + source[start:quote]
	content := quote + width
	literal := width == 1
	for i := content; i < len(source); i++ {
		if strings.HasPrefix(source[i:], delimiter) {
			return source[content:i], i + len(delimiter), literal
		}
		if source[i] == '\n' && width == 1 {
			return "", -1, false
		}
		if source[i] != '\\' || !strings.HasPrefix(source[i:], escape) {
			continue
		}
		literal = false
		i += len(escape)
		if i < len(source) && source[i] == '(' {
			end := swiftInterpolation(source, i+1, depth+1)
			if end < 0 {
				return "", -1, false
			}
			i = end - 1
		}
	}
	return "", -1, false
}

func swiftInterpolation(source string, at, depth int) int {
	nesting := 1
	for i := at; i < len(source); i++ {
		if end, matched := swiftComment(source, i); matched {
			if end < 0 {
				return -1
			}
			i = end - 1
			continue
		}
		quote := i
		for quote < len(source) && source[quote] == '#' {
			quote++
			if quote-i > 64 {
				return -1
			}
		}
		if quote < len(source) && source[quote] == '"' {
			_, end, _ := swiftString(source, i, quote, depth)
			if end < 0 {
				return -1
			}
			i = end - 1
			continue
		}
		if source[i] == '(' {
			nesting++
		} else if source[i] == ')' {
			nesting--
			if nesting == 0 {
				return i + 1
			}
		}
	}
	return -1
}

func swiftRegexContext(tokens []swiftToken) bool {
	if len(tokens) == 0 {
		return true
	}
	prev := tokens[len(tokens)-1]
	return strings.ContainsRune("=(:,[~?!&|", rune(prev.kind)) || prev.kind == 'i' && prev.text == "return"
}

func swiftRegex(source string, at, hashes int) int {
	closing := "/" + strings.Repeat("#", hashes)
	for i := at; i < len(source); i++ {
		if source[i] == '\\' {
			i++
			continue
		}
		if strings.HasPrefix(source[i:], closing) {
			return i + len(closing)
		}
		if hashes == 0 && source[i] == '\n' {
			break
		}
	}
	return -1
}
