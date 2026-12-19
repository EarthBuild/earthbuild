package cli

import (
	"fmt"
	"strings"
)

// EnvRE says which RUN steps are given an execution service.
//
// `block`, the default, is the steps inside a WITH RE block. `always` is every
// RUN, so a build tool that finds the service by itself (`/run/earthbuild/`)
// needs no WITH RE in the Earthfile.
const EnvRE = "EARTH_RE"

// actionsAlwaysFromEnv reads EARTH_RE.
//
// **An unrecognised value is refused, not defaulted**, for EARTH_DIGEST's
// reason: `on` silently read as `block` is a build that never reaches the
// service, and nothing anywhere saying why.
func actionsAlwaysFromEnv(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "block":
		return false, nil
	case "always":
		return true, nil
	default:
		return false, fmt.Errorf(
			"%s is set to %q, which is not a value it takes"+
				"\n  it is one of: block (the default: only steps inside WITH RE),"+
				" always (every RUN)", EnvRE, v)
	}
}
