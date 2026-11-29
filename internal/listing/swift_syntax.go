package listing

import "errors"

var errInvalidSwiftManifest = errors.New("invalid Swift manifest")

type swiftDeclaration struct {
	URL, Name, Requirement, Kind string
	Unsupported, Computed        bool
}

// parseSwiftDeclarations reads only the dependency argument of a direct
// top-level package initializer. It tracks unsupported expressions without
// evaluating their values or reading files they mention.
func parseSwiftDeclarations(source []byte) ([]swiftDeclaration, bool, error) {
	tokens, err := lexSwiftManifest(string(source))
	if err != nil {
		return nil, false, err
	}
	conditional, mutable := false, false
	var roots []int
	for i := 0; i < len(tokens); i++ {
		if tokens[i].text == "#if" && tokens[i].kind == 'i' {
			conditional = true
		}
		if opening := swiftPackageInitializer(tokens, i); opening >= 0 {
			roots = append(roots, opening)
			i = tokens[opening].end
			// A chained or combined initializer does not represent the
			// final package value with static confidence.
			if i+1 < len(tokens) {
				switch tokens[i+1].kind {
				case '.', '+', '?', '{', ',', '(', '[':
					mutable = true
				}
			}
			continue
		}
		if tokens[i].kind == 'i' && tokens[i].text == "package" {
			mutable = true
		}
		if tokens[i].end > i {
			// A closure or call may also mutate the root package.
			for _, token := range tokens[i+1 : tokens[i].end] {
				if token.kind == 'i' && token.text == "package" {
					mutable = true
				}
			}
			i = tokens[i].end
		}
	}
	if len(roots) == 0 {
		return nil, false, nil
	}
	trusted := len(roots) == 1 && !conditional && !mutable
	complete := trusted
	var rows []swiftDeclaration
	for _, root := range roots {
		arguments := swiftArguments(tokens, root)
		found := false
		for _, arg := range arguments {
			label, start, ok := swiftLabel(tokens, arg)
			if !ok || label != "dependencies" {
				continue
			}
			if found {
				complete, trusted = false, false
			}
			found = true
			if start >= arg.end || tokens[start].kind != '[' {
				complete = false
				continue
			}
			computed := tokens[start].end+1 != arg.end
			complete = complete && !computed
			for _, entry := range swiftArguments(tokens, start) {
				row := swiftDependency(tokens, entry)
				row.Computed = row.Computed || computed
				rows = append(rows, row)
				complete = complete && !row.Computed
			}
		}
	}
	if !trusted {
		for i := range rows {
			rows[i].Computed = true
		}
	}
	return rows, complete, nil
}

func swiftPackageInitializer(tokens []swiftToken, at int) int {
	if !(swiftIdent(tokens, at, "let") || swiftIdent(tokens, at, "var")) || !swiftIdent(tokens, at+1, "package") {
		return -1
	}
	at = swiftSkipType(tokens, at+2)
	if !swiftPunctuation(tokens, at, '=') {
		return -1
	}
	at++
	if swiftIdent(tokens, at, "PackageDescription") && swiftPunctuation(tokens, at+1, '.') {
		at += 2
	}
	if swiftIdent(tokens, at, "Package") && swiftPunctuation(tokens, at+1, '(') {
		return at + 1
	}
	return -1
}

func swiftSkipType(tokens []swiftToken, at int) int {
	if !swiftPunctuation(tokens, at, ':') {
		return at
	}
	at++
	if swiftIdent(tokens, at, "PackageDescription") && swiftPunctuation(tokens, at+1, '.') {
		at += 2
	}
	if swiftIdent(tokens, at, "Package") {
		at++
	}
	return at
}

type swiftSpan struct{ start, end int }

func swiftArguments(tokens []swiftToken, opening int) []swiftSpan {
	var arguments []swiftSpan
	start, end := opening+1, tokens[opening].end
	for i := start; i < end; i++ {
		if tokens[i].kind == ',' {
			arguments = append(arguments, swiftSpan{start, i})
			start = i + 1
		} else if tokens[i].end > i {
			i = tokens[i].end
		}
	}
	if start < end {
		arguments = append(arguments, swiftSpan{start, end})
	}
	return arguments
}

func swiftLabel(tokens []swiftToken, span swiftSpan) (label string, start int, ok bool) {
	if span.start+1 < span.end && tokens[span.start].kind == 'i' && tokens[span.start+1].kind == ':' {
		return tokens[span.start].text, span.start + 2, true
	}
	return "", span.start, false
}

func swiftDependency(tokens []swiftToken, span swiftSpan) swiftDeclaration {
	i := span.start
	// Recognize .package(...) and the fully qualified Package.Dependency form.
	if i+4 < span.end && swiftIdent(tokens, i, "Package") && swiftPunctuation(tokens, i+1, '.') &&
		swiftIdent(tokens, i+2, "Dependency") {
		i += 3
	}
	if i+2 >= span.end || !swiftPunctuation(tokens, i, '.') || !swiftIdent(tokens, i+1, "package") ||
		!swiftPunctuation(tokens, i+2, '(') {
		return swiftDeclaration{Computed: true}
	}
	d := swiftDeclaration{Computed: tokens[i+2].end+1 != span.end}
	seen := make(map[string]bool)
	for _, arg := range swiftArguments(tokens, i+2) {
		label, start, labeled := swiftLabel(tokens, arg)
		if seen[label] {
			d.Computed = true
			continue
		}
		seen[label] = true
		value, literal := swiftLiteral(tokens, start, arg.end)
		switch {
		case label == "name":
			d.Name, d.Computed = value, d.Computed || !literal
		case label == "url":
			d.URL, d.Computed = value, d.Computed || !literal
		case label == "path" || label == "id" || label == "branch" || label == "revision":
			d.Unsupported, d.Computed = true, d.Computed || !literal
		case label == "exact" || label == "from":
			d.Requirement, d.Kind = value, label
			d.Computed = d.Computed || !literal
		case !labeled:
			requirement, kind, unsupported := swiftRequirement(tokens, start, arg.end)
			d.Requirement, d.Kind = requirement, kind
			d.Unsupported = d.Unsupported || unsupported
			// A known requirement constructor may still have a computed value.
			d.Computed = d.Computed || requirement == ""
		default:
			d.Computed = true
		}
	}
	if !seen["url"] && !d.Unsupported {
		d.Computed = true
	}
	if !d.Unsupported && d.Kind == "" {
		d.Computed = true
	}
	// Multiple requirement/source choices cannot coexist in a supported call.
	requirements := 0
	for _, key := range []string{"exact", "from", "branch", "revision", ""} {
		if seen[key] {
			requirements++
		}
	}
	if requirements > 1 || seen["url"] && (seen["path"] || seen["id"]) {
		d.Computed = true
	}
	return d
}

func swiftRequirement(tokens []swiftToken, start, end int) (requirement, kind string, unsupported bool) {
	if start+3 < end && swiftPunctuation(tokens, start, '.') && tokens[start+1].kind == 'i' &&
		swiftPunctuation(tokens, start+2, '(') && tokens[start+2].end+1 == end {
		kind = tokens[start+1].text
		at := start + 3
		switch kind {
		case "upToNextMajor", "upToNextMinor":
			if swiftIdent(tokens, at, "from") && swiftPunctuation(tokens, at+1, ':') {
				at += 2
			}
		case "branch", "revision":
			unsupported = true
		case "exact":
		default:
			return "", "", false
		}
		requirement, _ = swiftLiteral(tokens, at, end-1)
		if unsupported && requirement != "" {
			// Return only an inert marker. Branch names can contain private data.
			requirement = kind
		}
		return requirement, kind, unsupported
	}
	if end-start == 3 && tokens[start].kind == 's' && tokens[end-1].kind == 's' &&
		(tokens[start+1].text == "..<" || tokens[start+1].text == "...") {
		return tokens[start].text + tokens[start+1].text + tokens[end-1].text, "range", false
	}
	return "", "", false
}

func swiftLiteral(tokens []swiftToken, start, end int) (string, bool) {
	if end-start != 1 || tokens[start].kind != 's' {
		return "", false
	}
	return tokens[start].text, true
}

func swiftIdent(tokens []swiftToken, at int, text string) bool {
	return at < len(tokens) && tokens[at].kind == 'i' && tokens[at].text == text
}

func swiftPunctuation(tokens []swiftToken, at int, kind byte) bool {
	return at < len(tokens) && tokens[at].kind == kind
}
