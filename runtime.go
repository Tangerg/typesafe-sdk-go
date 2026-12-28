package typesafe

import (
	"runtime"
	"strings"
)

// runtimeDescription cannot change while the process runs.
var runtimeDescription = describeRuntime()

// describeRuntime reports the Go toolchain and platform for the
// X-TypeSafe-Runtime header, in the shape the other SDKs use for their own
// runtimes: name/version (os; arch). The version is reported as it stands, because
// an unreleased toolchain calls itself "devel +hash" rather than "go1.25.0".
func describeRuntime() string {
	return "go/" + strings.TrimPrefix(runtime.Version(), "go") +
		" (" + runtime.GOOS + "; " + runtime.GOARCH + ")"
}
