// Package buildinfo holds Veyra's version metadata. Version and Commit
// are intended to be overridden at build time via:
//
//	go build -ldflags "-X veyra/internal/buildinfo.Version=0.1.0 -X veyra/internal/buildinfo.Commit=$(git rev-parse HEAD)"
//
// and are left at their development defaults for `go run`/unversioned
// builds, which is the common path during this implementation phase.
package buildinfo

import "runtime"

// Version is Veyra's release version, or "dev" for an unreleased build.
var Version = "dev"

// Commit is the VCS commit the binary was built from, or "unknown" if
// not supplied at build time.
var Commit = "unknown"

// GoVersion returns the Go toolchain version used to build the running
// binary.
func GoVersion() string {
	return runtime.Version()
}
