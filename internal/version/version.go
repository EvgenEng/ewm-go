// Package version holds the build version, set by the release build.
package version

// Version is "dev" for a local build; a release build replaces it with the
// tag through -ldflags "-X github.com/EvgenEng/ewm-go/internal/version.Version=v1.0.0".
var Version = "dev"
