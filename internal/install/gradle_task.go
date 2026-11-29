package install

import (
	"fmt"
	"os"
	"strings"
)

const gradleResolveTask = ":dependencyPulseResolve"

const gradleResolveScript = `import org.gradle.api.artifacts.component.ModuleComponentIdentifier
import org.gradle.api.artifacts.component.ModuleComponentSelector
import org.gradle.api.artifacts.result.ResolvedDependencyResult

gradle.projectsEvaluated {
    def root = gradle.rootProject
    root.tasks.register('dependencyPulseResolve') {
        doLast {
            def classpath = root.configurations.getByName('compileClasspath')
            def edges = classpath.incoming.resolutionResult.root.dependencies.findAll { edge ->
                def requested = edge.requested
                !edge.constraint && requested instanceof ModuleComponentSelector &&
                    requested.group == '%s' && requested.module == '%s'
            }
            def edge = edges.size() == 1 ? edges.first() : null
            def selected = edge instanceof ResolvedDependencyResult ? edge.selected.id : null
            if (!(selected instanceof ModuleComponentIdentifier) ||
                    selected.group != '%s' || selected.module != '%s' || selected.version != '%s') {
                throw new GradleException('Could not resolve the exact checked dependency.')
            }
            classpath.resolve()
        }
    }
}
`

// writeGradleResolveScript encodes the already validated ASCII Maven coordinates.
func writeGradleResolveScript(coordinate, version string) (string, error) {
	group, module, _ := strings.Cut(coordinate, ":")
	file, err := os.CreateTemp("", "dependency-pulse-gradle-*.init.gradle")
	if err != nil {
		return "", err
	}
	path := file.Name()
	_, writeErr := fmt.Fprintf(file, gradleResolveScript, group, module, group, module, version)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		os.Remove(path)
		if writeErr != nil {
			return "", writeErr
		}
		return "", closeErr
	}
	return path, nil
}
