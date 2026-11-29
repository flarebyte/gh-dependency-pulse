package install

import "errors"

func applyGradleEdit(dir, name string, before, after []byte) (func() error, error) {
	if name != "build.gradle.kts" && name != "build.gradle" {
		return nil, errors.New("Unexpected Gradle build file path.")
	}
	return applyManifestEdit(dir, name, before, after)
}
