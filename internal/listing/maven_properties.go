package listing

import "strings"

func mavenProperties(pom mavenPOM) map[string]string {
	properties := make(map[string]string)
	for _, block := range pom.Properties {
		if block.XMLName.Space != pom.XMLName.Space {
			continue
		}
		for _, field := range block.Values {
			if field.XMLName.Space != pom.XMLName.Space {
				continue
			}
			name := field.XMLName.Local
			if _, duplicate := properties[name]; duplicate || len(field.Children) != 0 {
				properties[name] = ""
			} else {
				properties[name] = strings.TrimSpace(field.Text)
			}
		}
	}

	for name, fields := range map[string][]mavenScalar{"version": pom.Version, "groupId": pom.Group, "artifactId": pom.Artifact} {
		value, _ := mavenField(fields, pom.XMLName.Space)
		properties["project."+name] = value
		properties["pom."+name] = value
	}
	return properties
}

func mavenResolve(raw string, properties map[string]string) (string, bool) {
	budget := 64
	return expandMavenProperty(raw, properties, &budget)
}

func expandMavenProperty(raw string, properties map[string]string, budget *int) (string, bool) {
	var result strings.Builder
	for {
		prefix, expression, found := strings.Cut(raw, "${")
		if result.Len()+len(prefix) > 512 {
			return "", false
		}
		result.WriteString(prefix)
		if !found {
			return result.String(), true
		}
		key, suffix, closed := strings.Cut(expression, "}")
		entry := properties[key]
		if !closed || entry == "" || *budget <= 0 || strings.HasPrefix(key, "env.") ||
			strings.ContainsAny(key, "${}:/\\") {
			return "", false
		}
		*budget--
		expanded, ok := expandMavenProperty(entry, properties, budget)
		if !ok || result.Len()+len(expanded) > 512 {
			return "", false
		}
		result.WriteString(expanded)
		raw = suffix
	}
}
