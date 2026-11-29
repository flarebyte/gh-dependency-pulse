package listing

import (
	"strconv"
	"strings"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
)

// pythonVersionMatches handles common numeric PEP 440 constraints. It declines
// other ordering forms instead of treating an unproven locked version as exact.
func pythonVersionMatches(spec, version string, descriptor ecosystem.Descriptor) bool {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return true
	}
	if exact, ok := pythonExactPin(spec, descriptor); ok {
		return exact == version
	}
	if strings.HasPrefix(spec, "(") && strings.HasSuffix(spec, ")") {
		spec = spec[1 : len(spec)-1]
	}
	current, ok := pythonReleaseNumbers(version)
	if !ok {
		return false
	}
	for _, item := range strings.Split(spec, ",") {
		if !pythonConstraint(strings.TrimSpace(item), current) {
			return false
		}
	}
	return true
}

func pythonConstraint(item string, current []uint64) bool {
	for _, op := range []string{"~=", "==", "!=", ">=", "<=", ">", "<"} {
		raw, found := strings.CutPrefix(item, op)
		if !found {
			continue
		}
		raw = strings.TrimSpace(raw)
		prefix, wildcard := strings.CutSuffix(raw, ".*")
		target, ok := pythonReleaseNumbers(prefix)
		if !ok {
			return false
		}
		if wildcard {
			return op == "==" && pythonNumberPrefix(current, target) ||
				op == "!=" && !pythonNumberPrefix(current, target)
		}
		comparison := pythonCompareNumbers(current, target)
		switch op {
		case "~=":
			return len(target) >= 2 && comparison >= 0 && pythonNumberPrefix(current, target[:len(target)-1])
		case "==":
			return comparison == 0
		case "!=":
			return comparison != 0
		case ">=":
			return comparison >= 0
		case "<=":
			return comparison <= 0
		case ">":
			return comparison > 0
		case "<":
			return comparison < 0
		}
	}
	return false
}

func pythonReleaseNumbers(raw string) ([]uint64, bool) {
	var result []uint64
	for _, part := range strings.Split(raw, ".") {
		value, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return nil, false
		}
		result = append(result, value)
	}
	return result, true
}

func pythonNumberPrefix(version, prefix []uint64) bool {
	for i, component := range prefix {
		if pythonAt(version, i) != component {
			return false
		}
	}
	return true
}

func pythonCompareNumbers(a, b []uint64) int {
	for i := range max(len(a), len(b)) {
		left, right := pythonAt(a, i), pythonAt(b, i)
		if left < right {
			return -1
		}
		if left > right {
			return 1
		}
	}
	return 0
}

func pythonAt(version []uint64, index int) uint64 {
	if index >= len(version) {
		return 0
	}
	return version[index]
}
