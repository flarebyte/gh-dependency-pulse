// Package install delegates checked releases to native package managers.
package install

import (
	"errors"
	"os"
	"runtime"
	"strings"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
)

// Manager describes a supported native install command and its setup guidance.
type Manager struct {
	executable string
	setup      string
	setupURL   string
	descriptor ecosystem.Descriptor
	args       func(name, version string) []string
}

// Resolve selects a supported manager without inspecting the environment.
func Resolve(id string) (Manager, bool) {
	var manager Manager
	switch id {
	case "npm":
		manager = Manager{executable: "npm",
			setup:    "Install the latest stable Node.js with npm using a Node version manager.",
			setupURL: "https://docs.npmjs.com/downloading-and-installing-node-js-and-npm/",
			args: func(name, version string) []string {
				return []string{"install", "--save-exact", name + "@" + version}
			}}
	case "cargo":
		manager = Manager{executable: "cargo",
			setup:    "Install the latest stable Rust toolchain with rustup. Cargo is included.",
			setupURL: "https://doc.rust-lang.org/cargo/getting-started/installation.html",
			args: func(name, version string) []string {
				return []string{"add", name + "@=" + version}
			}}
	case "uv":
		manager = Manager{executable: "uv",
			setup:    "With Homebrew installed, run brew install uv. Otherwise use the official standalone installer.",
			setupURL: "https://docs.astral.sh/uv/getting-started/installation/",
			args: func(name, version string) []string {
				return []string{"add", name + "==" + version}
			}}
	case "dart":
		manager = Manager{executable: "dart",
			setup:    "With Homebrew installed, run brew tap dart-lang/dart then brew install dart. Otherwise follow the official SDK installation guide.",
			setupURL: "https://dart.dev/get-dart",
			args: func(name, version string) []string {
				return []string{"pub", "add", name + ":" + version}
			}}
	case "gradle":
		manager = Manager{executable: "gradlew",
			setup:    "Restore the project Gradle wrapper from version control. Install a compatible JDK if Java is missing.",
			setupURL: "https://docs.gradle.org/current/userguide/gradle_wrapper.html"}
	case "swift":
		manager = Manager{executable: "swift",
			setup:    "Install the latest stable Swift toolchain using Swiftly. SwiftPM is included.",
			setupURL: "https://www.swift.org/install/macos/"}
	case "go":
		manager = Manager{executable: "go",
			setup:    "Install the latest stable Go macOS package for your Mac architecture.",
			setupURL: "https://go.dev/doc/install",
			args: func(name, version string) []string {
				return []string{"get", name + "@" + version}
			}}
	default:
		return Manager{}, false
	}
	manager.descriptor, _ = ecosystem.Resolve(id)
	return manager, true
}

// ValidateOperand requires a canonical package name that cannot start a native option.
func (m Manager) ValidateOperand(name string) bool {
	if m.executable == "" || strings.HasPrefix(name, "-") {
		return false
	}
	// Dart interprets these prefixes as dependency sections rather than package names.
	if m.executable == "dart" && (name == "dev" || name == "override") {
		return false
	}
	canonical, valid := m.descriptor.PackageName(name)
	return valid && canonical == name
}

// ValidateEnvironment checks whether the manager uses the supported default host.
func (m Manager) ValidateEnvironment() error {
	if m.executable == "gradlew" && runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return errors.New("Gradle install requires macOS or Linux. Use check gradle to check the release and Gradle to install it manually.")
	}
	if m.executable == "dart" {
		switch os.Getenv("PUB_HOSTED_URL") {
		case "", "https://pub.dev", "https://pub.dev/":
		default:
			return errors.New("Pub install requires the public pub.dev host. Check PUB_HOSTED_URL.")
		}
	}
	return nil
}
