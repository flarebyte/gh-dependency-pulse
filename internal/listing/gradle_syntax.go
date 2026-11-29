package listing

import (
	"errors"
	"strings"
	"unicode/utf8"
)

var errInvalidGradleScript = errors.New("invalid Gradle build script")

type gradleDeclaration struct {
	Configuration string
	Literal       string
	Alias         string
	Unsupported   bool
	Computed      bool
}

type gradleToken struct {
	kind   byte
	text   string
	end    int
	offset int
}

// parseGradleDeclarations recognizes a bounded subset of both DSLs. Nested
// project declarations, strings, and comments are never parsed as root calls.
func parseGradleDeclarations(src []byte) ([]gradleDeclaration, bool, error) {
	tokens, err := lexGradle(src)
	if err != nil {
		return nil, false, err
	}
	var rows []gradleDeclaration
	complete := true
	publicRepositories := true
	for i := 0; i < len(tokens); {
		start := i
		i = gradleStatementEnd(tokens, i)
		statement := gradleTrim(tokens[start:i])
		if len(statement) < 2 {
			continue
		}
		if statement[0].kind == 'i' && statement[0].text == "dependencies" && statement[1].kind == '{' {
			end := statement[1].end - start
			for j := start + 2; j < start+end; {
				next := gradleStatementEnd(tokens[:start+end], j)
				decls, ok := gradleStatement(tokens, j, next)
				rows = append(rows, decls...)
				complete = complete && ok
				j = next
			}
			complete = complete && len(statement) == end+1
			continue
		}
		if statement[0].kind != 'i' {
			continue
		}
		if statement[0].text == "repositories" && statement[1].kind == '{' {
			publicRepositories = gradleCentralRepositories(tokens, start+1) && publicRepositories
			continue
		}
		if statement[0].text == "apply" {
			for _, token := range statement[1:] {
				if token.kind == 'i' && token.text == "from" {
					complete = false
					break
				}
			}
			continue
		}
		if statement[0].text == "dependencies" && len(statement) > 3 && statement[1].kind == '.' &&
			statement[2].kind == 'i' && statement[2].text == "add" {
			decls, ok := gradleStatement(tokens, start+2, i)
			rows = append(rows, decls...)
			complete = complete && ok
			continue
		}
		switch statement[0].text {
		case "buildscript", "subprojects", "project", "plugins", "pluginManagement":
			continue
		}
		for _, token := range statement {
			if token.kind == 'i' && token.text == "dependencies" {
				complete = false
				break
			}
		}
	}
	if !publicRepositories {
		for i := range rows {
			rows[i].Unsupported = true
		}
	}
	return rows, complete, nil
}

func gradleCentralRepositories(tokens []gradleToken, opening int) bool {
	end := tokens[opening].end
	for i := opening + 1; i < end; {
		next := gradleStatementEnd(tokens[:end], i)
		repository := gradleTrim(tokens[i:next])
		i = next
		if len(repository) == 0 {
			continue
		}
		if len(repository) != 3 || repository[0].kind != 'i' || repository[0].text != "mavenCentral" ||
			repository[1].kind != '(' || repository[2].kind != ')' {
			return false
		}
	}
	return true
}

func gradleStatementEnd(tokens []gradleToken, start int) int {
	for i := start; i < len(tokens); i++ {
		switch tokens[i].kind {
		case '(', '[', '{':
			i = tokens[i].end
		case ';':
			return i + 1
		case '\n':
			if i > start && (tokens[i-1].kind == ',' || tokens[i-1].kind == '+') {
				continue
			}
			// A following closure can configure the dependency itself.
			next := i + 1
			for next < len(tokens) && tokens[next].kind == '\n' {
				next++
			}
			if i > start && next < len(tokens) && tokens[next].kind == '{' && tokens[i-1].kind != '}' {
				i = next - 1
				continue
			}
			return i + 1
		}
	}
	return len(tokens)
}

func gradleTrim(tokens []gradleToken) []gradleToken {
	for len(tokens) > 0 && tokens[0].kind == '\n' {
		tokens = tokens[1:]
	}
	for len(tokens) > 0 && (tokens[len(tokens)-1].kind == '\n' || tokens[len(tokens)-1].kind == ';') {
		tokens = tokens[:len(tokens)-1]
	}
	return tokens
}

func gradleStatement(tokens []gradleToken, start, end int) ([]gradleDeclaration, bool) {
	stmt := gradleTrim(tokens[start:end])
	if len(stmt) == 0 {
		return nil, true
	}
	configuration := stmt[0].text
	if configuration == "constraints" && len(stmt) > 1 && stmt[1].kind == '{' {
		return nil, true
	}
	if (stmt[0].kind != 'i' && stmt[0].kind != 's') || len(stmt) < 2 ||
		(configuration != "add" && stmt[0].kind != 's' && !gradleConfiguration(configuration)) {
		return nil, false
	}
	args := stmt[1:]
	computed := false
	if args[0].kind == '(' {
		close := args[0].end
		args = tokens[start+2 : close]
		computed = len(gradleTrim(tokens[close+1:end])) != 0
	} else {
		for i, token := range args {
			if token.kind == '{' {
				args, computed = args[:i], true
				break
			}
		}
	}
	args = gradleTrim(args)
	if configuration == "add" {
		var parts [][]gradleToken
		parts = gradleArguments(args)
		if len(parts) != 2 || len(parts[0]) != 1 || parts[0][0].kind != 's' || !gradleIdent(parts[0][0].text) {
			return nil, false
		}
		configuration, args = parts[0][0].text, parts[1]
	}
	if !gradleIdent(configuration) {
		return nil, false
	}
	var rows []gradleDeclaration
	if len(args) >= 2 && args[0].kind == 'i' && (args[1].kind == ':' || args[1].kind == '=') {
		decl := gradleNamedArguments(gradleArguments(args))
		rows = append(rows, decl)
	} else {
		for _, part := range gradleArguments(args) {
			rows = append(rows, gradleArgument(part))
		}
	}
	complete := len(rows) != 0 && !computed
	for i := range rows {
		rows[i].Configuration = configuration
		rows[i].Computed = rows[i].Computed || computed
		complete = complete && !rows[i].Computed
	}
	return rows, complete
}

func gradleArguments(tokens []gradleToken) [][]gradleToken {
	var args [][]gradleToken
	var current []gradleToken
	depth := 0
	for _, token := range tokens {
		switch token.kind {
		case '\n':
			continue
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				args = append(args, current)
				current = nil
				continue
			}
		}
		current = append(current, token)
	}
	if len(current) != 0 {
		args = append(args, current)
	}
	return args
}

func gradleNamedArguments(parts [][]gradleToken) gradleDeclaration {
	var group, name, version string
	computed := false
	seen := map[string]bool{}
	for _, part := range parts {
		if len(part) < 3 || part[0].kind != 'i' || (part[1].kind != ':' && part[1].kind != '=') {
			return gradleDeclaration{Computed: true}
		}
		key := part[0].text
		if seen[key] {
			return gradleDeclaration{Computed: true}
		}
		seen[key] = true
		if len(part) != 3 || part[2].kind != 's' {
			computed = true
			continue
		}
		switch key {
		case "group":
			group = part[2].text
		case "name":
			name = part[2].text
		case "version":
			version = part[2].text
		default:
			computed = true
		}
	}
	if group == "" || name == "" || strings.ContainsAny(group+name, ":@") {
		return gradleDeclaration{Computed: true}
	}
	result := gradleDeclaration{Literal: group + ":" + name, Computed: computed}
	if version != "" && !computed {
		result.Literal += ":" + version
		// Gradle parses strict shorthand in a single coordinate string, not
		// in the version field of named-argument notation.
		result.Computed = strings.Contains(version, "!!")
	}
	return result
}

func gradleArgument(tokens []gradleToken) gradleDeclaration {
	if len(tokens) == 0 {
		return gradleDeclaration{Computed: true}
	}
	first := tokens[0]
	if len(tokens) == 1 && first.kind == 's' {
		return gradleDeclaration{Literal: first.text}
	}
	if first.kind == 's' || first.kind == 'x' {
		fields := strings.SplitN(first.text, ":", 3)
		if len(fields) == 3 && fields[0] != "" && fields[1] != "" && !strings.ContainsAny(fields[0]+fields[1], "$@") {
			return gradleDeclaration{Literal: fields[0] + ":" + fields[1], Computed: true}
		}
		return gradleDeclaration{Computed: true}
	}
	if first.kind == 'i' && first.text == "libs" && len(tokens) >= 3 {
		var alias strings.Builder
		for i, token := range tokens[1:] {
			if (i%2 == 0 && token.kind != '.') || (i%2 == 1 && token.kind != 'i') {
				return gradleDeclaration{Alias: alias.String(), Computed: true}
			}
			if i%2 == 0 {
				if alias.Len() > 0 {
					alias.WriteByte('.')
				}
			} else {
				alias.WriteString(token.text)
			}
		}
		return gradleDeclaration{Alias: strings.TrimSuffix(alias.String(), "."), Computed: len(tokens)%2 == 0}
	}
	if first.kind == 'i' {
		switch first.text {
		case "project", "projects", "files", "fileTree", "gradleApi", "gradleTestKit", "localGroovy", "platform", "enforcedPlatform", "testFixtures":
			decl := gradleDeclaration{Unsupported: true}
			if len(tokens) == 4 && tokens[1].kind == '(' && tokens[2].kind == 's' && tokens[3].kind == ')' &&
				(first.text == "platform" || first.text == "enforcedPlatform") {
				decl.Literal = tokens[2].text
			}
			return decl
		}
	}
	return gradleDeclaration{Computed: true}
}

func gradleConfiguration(name string) bool {
	switch name {
	case "implementation", "api", "runtimeOnly", "compileOnly", "compileOnlyApi", "annotationProcessor",
		"testImplementation", "testRuntimeOnly", "testCompileOnly", "testAnnotationProcessor",
		"testCompileClasspath", "testRuntimeClasspath", "kapt", "ksp":
		return true
	}
	for _, suffix := range []string{"Implementation", "Api", "RuntimeOnly", "CompileOnly", "CompileOnlyApi", "AnnotationProcessor"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

func gradleIdent(name string) bool {
	if name == "" || len(name) > 128 || !gradleIdentStart(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !gradleIdentByte(name[i]) {
			return false
		}
	}
	return true
}

func gradleIdentStart(b byte) bool { return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }
func gradleIdentByte(b byte) bool  { return gradleIdentStart(b) || b >= '0' && b <= '9' }

func lexGradle(src []byte) ([]gradleToken, error) {
	if !utf8.Valid(src) {
		return nil, errInvalidGradleScript
	}
	script := strings.TrimPrefix(string(src), "\ufeff")
	bomSize := len(src) - len(script)
	var tokens []gradleToken
	var openings []int
	for i := 0; i < len(script); {
		kind := script[i]
		start := i
		i++
		if len(tokens) >= 262144 {
			return nil, errInvalidGradleScript
		}
		switch kind {
		case ' ', '\t', '\r', '\f':
			continue
		case '/':
			if i < len(script) && script[i] == '/' {
				i = gradleLineEnd(script, i+1)
				continue
			}
			if i < len(script) && script[i] == '*' {
				var ok bool
				i, ok = gradleCommentEnd(script, i+1)
				if !ok {
					return nil, errInvalidGradleScript
				}
				if strings.ContainsRune(script[start:i], '\n') {
					tokens = append(tokens, gradleToken{kind: '\n', offset: start + bomSize})
				}
				continue
			}
			if gradleSlashCanOpen(tokens) {
				end := gradleSlashEnd(script, i, false)
				if end < 0 {
					return nil, errInvalidGradleScript
				}
				i = end
				tokens = append(tokens, gradleToken{kind: 'x', offset: start + bomSize})
				continue
			}
		case '$':
			if i < len(script) && script[i] == '/' {
				end := gradleSlashEnd(script, i+1, true)
				if end < 0 {
					return nil, errInvalidGradleScript
				}
				i = end
				tokens = append(tokens, gradleToken{kind: 'x', offset: start + bomSize})
				continue
			}
		case '\'', '"', '`':
			value, end, static, ok := gradleString(script, start, 0)
			if !ok {
				return nil, errInvalidGradleScript
			}
			i = end
			kind = 'x'
			if static && script[start] != '`' {
				kind = 's'
			}
			tokens = append(tokens, gradleToken{kind: kind, text: value, offset: start + bomSize})
			continue
		case '(', '[', '{':
			if len(openings) >= 256 {
				return nil, errInvalidGradleScript
			}
			openings = append(openings, len(tokens))
		case ')', ']', '}':
			if len(openings) == 0 {
				return nil, errInvalidGradleScript
			}
			startIndex := openings[len(openings)-1]
			if (kind == ')' && tokens[startIndex].kind != '(') || (kind == ']' && tokens[startIndex].kind != '[') || (kind == '}' && tokens[startIndex].kind != '{') {
				return nil, errInvalidGradleScript
			}
			tokens[startIndex].end = len(tokens)
			openings = openings[:len(openings)-1]
		default:
			if gradleIdentStart(kind) {
				for i < len(script) && gradleIdentByte(script[i]) {
					i++
				}
				tokens = append(tokens, gradleToken{kind: 'i', text: script[start:i], offset: start + bomSize})
				continue
			}
		}
		tokens = append(tokens, gradleToken{kind: kind, offset: start + bomSize})
	}
	if len(openings) != 0 {
		return nil, errInvalidGradleScript
	}
	return tokens, nil
}

func gradleSlashCanOpen(tokens []gradleToken) bool {
	if len(tokens) == 0 {
		return true
	}
	previous := tokens[len(tokens)-1].kind
	if strings.ContainsRune("=(:,[{;\n", rune(previous)) {
		return true
	}
	// Groovy also accepts bare one-argument calls with a slashy argument.
	return previous == 'i' && (len(tokens) == 1 ||
		strings.ContainsRune("{;\n", rune(tokens[len(tokens)-2].kind)))
}

func gradleSlashEnd(script string, start int, dollar bool) int {
	for i := start; i < len(script); i++ {
		switch script[i] {
		case '\\':
			if !dollar && strings.HasPrefix(script[i:], "\\/") {
				i++
			}
		case '$':
			switch {
			case strings.HasPrefix(script[i:], "${"):
				end, ok := gradleInterpolationEnd(script, i+2, 0)
				if !ok {
					return -1
				}
				i = end - 1
			case dollar && i+1 < len(script) && (script[i+1] == '/' || script[i+1] == '$'):
				i++
			}
		case '/':
			if !dollar {
				return i + 1
			}
			if strings.HasPrefix(script[i:], "/$") {
				return i + 2
			}
		}
	}
	return -1
}

func gradleLineEnd(script string, start int) int {
	if end := strings.IndexByte(script[start:], '\n'); end >= 0 {
		return start + end
	}
	return len(script)
}

func gradleCommentEnd(script string, start int) (int, bool) {
	depth := 1
	for i := start; i+1 < len(script); i++ {
		switch script[i : i+2] {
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
	return 0, false
}

func gradleString(script string, start, depth int) (string, int, bool, bool) {
	if depth >= 32 {
		return "", 0, false, false
	}
	quote := script[start : start+1]
	if quote != "`" && strings.HasPrefix(script[start:], strings.Repeat(quote, 3)) {
		quote = strings.Repeat(quote, 3)
	}
	at := start + len(quote)
	static := true
	prefixEnd := len(script)
	for i := at; i < len(script); i++ {
		if strings.HasPrefix(script[i:], quote) {
			return script[at:min(i, prefixEnd)], i + len(quote), static, true
		}
		if script[i] == '\\' && len(quote) == 1 && quote != "`" {
			static = false
			prefixEnd = min(prefixEnd, i)
			i++
			continue
		}
		if script[i] == '\n' && len(quote) == 1 {
			return "", 0, false, false
		}
		if script[i] == '$' && quote[0] == '"' {
			static = false
			prefixEnd = min(prefixEnd, i)
			if i+1 < len(script) && script[i+1] == '{' {
				end, ok := gradleInterpolationEnd(script, i+2, depth)
				if !ok {
					return "", 0, false, false
				}
				i = end - 1
			}
		}
	}
	return "", 0, false, false
}

func gradleInterpolationEnd(script string, start, depth int) (int, bool) {
	nesting := 1
	for i := start; i < len(script); i++ {
		switch script[i] {
		case '\'', '"', '`':
			_, end, _, ok := gradleString(script, i, depth+1)
			if !ok {
				return 0, false
			}
			i = end - 1
		case '/':
			switch {
			case strings.HasPrefix(script[i:], "//"):
				i = gradleLineEnd(script, i+2)
			case strings.HasPrefix(script[i:], "/*"):
				end, ok := gradleCommentEnd(script, i+2)
				if !ok {
					return 0, false
				}
				i = end - 1
			}
		case '{':
			nesting++
		case '}':
			nesting--
			if nesting == 0 {
				return i + 1, true
			}
		}
	}
	return 0, false
}
