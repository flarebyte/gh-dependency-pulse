package listing

import (
	"errors"
	"io/fs"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"github.com/pelletier/go-toml/v2"
)

const gradleCatalogPath = "gradle/libs.versions.toml"

var (
	gradleAlias           = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]*([._-][a-zA-Z0-9]+)*$`)
	gradleAliasSeparators = strings.NewReplacer("-", ".", "_", ".")
)

type gradleCatalog struct {
	libraries map[string][]any
	versions  map[string]any
}

func loadGradleCatalog(dir string) (gradleCatalog, error) {
	src, err := readInput(dir, gradleCatalogPath)
	if errors.Is(err, fs.ErrNotExist) {
		return gradleCatalog{}, nil
	}
	if err != nil {
		return gradleCatalog{}, err
	}
	return parseGradleCatalog(src)
}

func parseGradleCatalog(src []byte) (gradleCatalog, error) {
	var data struct {
		Libraries map[string]any `toml:"libraries"`
		Versions  map[string]any `toml:"versions"`
	}
	if !utf8.Valid(src) || toml.Unmarshal(src, &data) != nil {
		return gradleCatalog{}, errors.New("invalid Gradle version catalog")
	}
	result := gradleCatalog{libraries: make(map[string][]any), versions: data.Versions}
	for name, literal := range data.Libraries {
		if gradleAlias.MatchString(name) {
			key := normalizeGradleAlias(name)
			result.libraries[key] = append(result.libraries[key], literal)
		}
	}
	return result, nil
}

func normalizeGradleAlias(name string) string {
	return gradleAliasSeparators.Replace(name)
}

func (c gradleCatalog) resolve(alias string) (coordinate, requirement string, ok, unsupportedVersion bool) {
	alias = strings.TrimPrefix(alias, "libs.")
	values := c.libraries[normalizeGradleAlias(alias)]
	if !gradleAlias.MatchString(alias) || len(values) != 1 {
		return "", "", false, false
	}
	switch entry := values[0].(type) {
	case string:
		pieces := strings.Split(entry, ":")
		if len(pieces) != 3 {
			return "", "", false, false
		}
		coordinate, requirement = pieces[0]+":"+pieces[1], pieces[2]
	case map[string]any:
		for key := range entry {
			switch key {
			case "module", "group", "name", "version":
			default:
				return "", "", false, false
			}
		}
		if module, exists := entry["module"]; exists {
			coordinate, ok = module.(string)
			if !ok || entry["group"] != nil || entry["name"] != nil {
				return "", "", false, false
			}
		} else {
			group, groupOK := entry["group"].(string)
			name, nameOK := entry["name"].(string)
			if !groupOK || !nameOK {
				return "", "", false, false
			}
			coordinate = group + ":" + name
		}
		if version, exists := entry["version"]; exists {
			switch value := version.(type) {
			case string:
				requirement = value
			case map[string]any:
				ref, found := value["ref"].(string)
				if !found || len(value) != 1 {
					// Keep the coordinate visible without using rich version evidence.
					unsupportedVersion = true
				} else {
					var found bool
					requirement, found = c.versions[ref].(string)
					unsupportedVersion = !found || requirement == ""
				}
			default:
				return "", "", false, false
			}
		}
	default:
		return "", "", false, false
	}
	descriptor, _ := ecosystem.Resolve("gradle")
	_, ok = descriptor.PackageName(coordinate)
	if requirement == "" {
		switch entry := values[0].(type) {
		case string:
			unsupportedVersion = true
		case map[string]any:
			_, versionPresent := entry["version"]
			unsupportedVersion = unsupportedVersion || versionPresent
		}
	}
	return coordinate, requirement, ok, unsupportedVersion
}
