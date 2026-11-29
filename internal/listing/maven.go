package listing

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
)

const mavenManifest = "pom.xml"

var errInvalidMavenPOM = errors.New("invalid pom.xml")

type mavenScalar struct {
	XMLName  xml.Name
	Text     string     `xml:",chardata"`
	Children []struct{} `xml:",any"`
}

type mavenDependency struct {
	XMLName    xml.Name
	Group      []mavenScalar `xml:"groupId"`
	Artifact   []mavenScalar `xml:"artifactId"`
	Version    []mavenScalar `xml:"version"`
	Scope      []mavenScalar `xml:"scope"`
	Optional   []mavenScalar `xml:"optional"`
	SystemPath []mavenScalar `xml:"systemPath"`
}

type mavenPOM struct {
	XMLName    xml.Name
	Group      []mavenScalar `xml:"groupId"`
	Artifact   []mavenScalar `xml:"artifactId"`
	Version    []mavenScalar `xml:"version"`
	Properties []struct {
		XMLName xml.Name
		Values  []mavenScalar `xml:",any"`
	} `xml:"properties"`
	Dependencies []struct {
		XMLName xml.Name
		Entries []mavenDependency `xml:"dependency"`
	} `xml:"dependencies"`
	Repositories []struct {
		XMLName xml.Name
		Entries []struct {
			XMLName xml.Name
			URL     []mavenScalar `xml:"url"`
		} `xml:"repository"`
	} `xml:"repositories"`
}

type mavenXML struct {
	*xml.Decoder
}

func (r mavenXML) Token() (xml.Token, error) {
	token, err := r.Decoder.Token()
	if _, directive := token.(xml.Directive); directive {
		return nil, errInvalidMavenPOM
	}
	return token, err
}

func listMaven(dir string) (Result, error) {
	src, err := readInput(dir, mavenManifest)
	if err != nil {
		return Result{}, err
	}
	src = bytes.TrimPrefix(src, []byte{0xef, 0xbb, 0xbf})
	decoder := xml.NewTokenDecoder(mavenXML{xml.NewDecoder(bytes.NewReader(src))})
	pom, err := decodeMavenPOM(decoder)
	if err != nil {
		return Result{}, err
	}

	result := Result{Ecosystem: "maven", Manifest: mavenManifest, Complete: true}
	properties := mavenProperties(pom)
	public := mavenPublicRepositories(pom, properties)
	seenDependencies := false
	for _, block := range pom.Dependencies {
		if block.XMLName.Space != pom.XMLName.Space {
			continue
		}
		if seenDependencies {
			return Result{}, errInvalidMavenPOM
		}
		seenDependencies = true
		for _, dependency := range block.Entries {
			if dependency.XMLName.Space == pom.XMLName.Space {
				row, valid := mavenRow(dependency, properties, public)
				result.Packages = append(result.Packages, row)
				result.Complete = result.Complete && valid
			}
		}
	}
	if !result.Complete {
		result.Warnings = append(result.Warnings, "Cannot interpret some Maven dependency declarations.")
	}
	return result, nil
}

func decodeMavenPOM(decoder *xml.Decoder) (mavenPOM, error) {
	var pom mavenPOM
	seen := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) && seen {
			return pom, nil
		}
		if err != nil {
			return mavenPOM{}, errInvalidMavenPOM
		}
		switch value := token.(type) {
		case xml.StartElement:
			if seen || !mavenProjectName(value.Name) || decoder.DecodeElement(&pom, &value) != nil {
				return mavenPOM{}, errInvalidMavenPOM
			}
			seen = true
		case xml.Comment, xml.ProcInst:
		case xml.CharData:
			if strings.TrimSpace(string(value)) != "" {
				return mavenPOM{}, errInvalidMavenPOM
			}
		default:
			return mavenPOM{}, errInvalidMavenPOM
		}
	}
}

func mavenProjectName(name xml.Name) bool {
	return name.Local == "project" && (name.Space == "" ||
		name.Space == "http://maven.apache.org/POM/4.0.0" ||
		name.Space == "http://maven.apache.org/POM/4.1.0")
}

func mavenField(fields []mavenScalar, namespace string) (value string, valid bool) {
	seen := false
	for _, field := range fields {
		if field.XMLName.Space != namespace {
			continue
		}
		if seen || len(field.Children) != 0 {
			return "", false
		}
		seen = true
		value = strings.TrimSpace(field.Text)
	}
	return value, true
}

func mavenPublicRepositories(pom mavenPOM, properties map[string]string) bool {
	for _, block := range pom.Repositories {
		if block.XMLName.Space != pom.XMLName.Space {
			continue
		}
		for _, repository := range block.Entries {
			if repository.XMLName.Space != pom.XMLName.Space {
				continue
			}
			raw, valid := mavenField(repository.URL, pom.XMLName.Space)
			address, ok := mavenResolve(raw, properties)
			switch strings.TrimSuffix(address, "/") {
			case "https://repo.maven.apache.org/maven2", "https://repo1.maven.org/maven2":
				if valid && ok {
					continue
				}
			}
			return false
		}
	}
	return true
}

func mavenRow(dependency mavenDependency, properties map[string]string, public bool) (Row, bool) {
	namespace := dependency.XMLName.Space
	rawGroup, groupValid := mavenField(dependency.Group, namespace)
	rawArtifact, artifactValid := mavenField(dependency.Artifact, namespace)
	requirement, versionValid := mavenField(dependency.Version, namespace)
	rawScope, scopeValid := mavenField(dependency.Scope, namespace)
	rawOptional, optionalValid := mavenField(dependency.Optional, namespace)
	systemPath, systemPathValid := mavenField(dependency.SystemPath, namespace)
	group, groupKnown := mavenResolve(rawGroup, properties)
	artifact, artifactKnown := mavenResolve(rawArtifact, properties)
	scope, scopeKnown := mavenResolve(rawScope, properties)
	optional, optionalKnown := mavenResolve(rawOptional, properties)
	row := Row{Package: "[unresolved Maven coordinate]", Requirement: mavenDisplay(requirement),
		Scope: "unknown", NativeScope: mavenDisplay(rawScope), VersionSource: "unknown"}

	if scopeValid && scopeKnown {
		switch scope {
		case "", "compile", "runtime":
			row.Scope = "prod"
		case "test":
			row.Scope = "dev"
		}
	}
	if optionalValid && optionalKnown && strings.EqualFold(optional, "true") {
		row.Scope = "optional"
	}
	descriptor, _ := ecosystem.Resolve("maven")
	name, nameValid := descriptor.PackageName(group + ":" + artifact)
	if groupKnown && artifactKnown && nameValid && len(name) <= 256 {
		row.Package = name
	}
	valid := groupValid && artifactValid && versionValid && scopeValid && optionalValid && systemPathValid
	row.UnsupportedSource = !public || scope == "system" || scope == "import" || !scopeKnown || !scopeValid || systemPath != "" ||
		!systemPathValid || row.Package == "[unresolved Maven coordinate]"
	version, versionKnown := mavenResolve(requirement, properties)
	exact, exactVersion := descriptor.ExactVersion(version)
	if valid && !row.UnsupportedSource && versionKnown && exactVersion && descriptor.ValidRelease(name, exact) {
		row.Version, row.VersionSource, row.Eligible = text(exact), "declared", true
	}
	return row, valid
}

func mavenDisplay(raw string) *string {
	if raw == "" {
		return nil
	}
	if len(raw) > 256 || strings.ContainsFunc(raw, func(r rune) bool {
		return !asciiLetterOrDigit(r) && !strings.ContainsRune(" .,[]()-_+${}", r)
	}) {
		return text("[unresolved Maven value]")
	}
	return text(raw)
}
