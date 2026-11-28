package ecosystem

import (
	"regexp"
	"strings"
)

var (
	pypiName       = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)
	pypiSeparators = regexp.MustCompile(`[-_.]+`)
	// PEP 440 permits alternate spellings for the epoch, pre, post, dev and local parts.
	pypiVersion = regexp.MustCompile(`(?i)^v?([0-9]+!)?([0-9]+(?:\.[0-9]+)*)(?:[-_.]?(alpha|beta|preview|pre|a|b|c|rc)[-_.]?([0-9]+)?)?(?:(?:-([0-9]+))|(?:[-_.]?(post|rev|r)[-_.]?([0-9]+)?))?(?:[-_.]?(dev)[-_.]?([0-9]+)?)?(?:\+([a-z0-9]+(?:[-_.][a-z0-9]+)*))?$`)
)

func normalizePyPIName(name string) string {
	return pypiSeparators.ReplaceAllString(strings.ToLower(name), "-")
}

func validPyPIVersion(version string) bool {
	return len(version) <= 256 && strings.IndexFunc(version, func(r rune) bool { return r > 127 }) < 0 &&
		pypiVersion.MatchString(version)
}

func normalizePyPIVersion(version string) string {
	if !validPyPIVersion(version) {
		return ""
	}
	parts := pypiVersion.FindStringSubmatch(strings.ToLower(version))

	var normalized strings.Builder
	if epoch := trimVersionNumber(strings.TrimSuffix(parts[1], "!")); epoch != "0" {
		normalized.WriteString(epoch + "!")
	}
	release := strings.Split(parts[2], ".")
	for i, n := range release {
		release[i] = trimVersionNumber(n)
	}
	normalized.WriteString(strings.Join(release, "."))
	if pre := parts[3]; pre != "" {
		switch pre {
		case "alpha":
			pre = "a"
		case "beta":
			pre = "b"
		case "c", "pre", "preview":
			pre = "rc"
		}
		normalized.WriteString(pre + trimVersionNumber(parts[4]))
	}
	if parts[5] != "" {
		normalized.WriteString(".post" + trimVersionNumber(parts[5]))
	} else if parts[6] != "" {
		normalized.WriteString(".post" + trimVersionNumber(parts[7]))
	}
	if parts[8] != "" {
		normalized.WriteString(".dev" + trimVersionNumber(parts[9]))
	}
	if parts[10] != "" {
		local := strings.Split(pypiSeparators.ReplaceAllString(parts[10], "."), ".")
		for i, component := range local {
			if strings.Trim(component, "0123456789") == "" {
				local[i] = trimVersionNumber(component)
			}
		}
		normalized.WriteString("+" + strings.Join(local, "."))
	}
	return normalized.String()
}

func trimVersionNumber(n string) string {
	if n = strings.TrimLeft(n, "0"); n == "" {
		return "0"
	}
	return n
}
