package cli

import (
	"strings"
	"testing"
)

// EARTH_RE reads as off, block or always, and refuses anything else.
//
// **An unrecognised value is refused, not defaulted** - EARTH_DIGEST's reason:
// someone who writes `on` and silently gets WITH RE-only has a build that just
// stops using the service, and nothing saying why.
func TestActionsAlwaysFromEnv(t *testing.T) {
	t.Parallel()

	for v, want := range map[string]bool{
		"": false, "block": false, "always": true, "Always": true, " always ": true,
	} {
		got, err := actionsAlwaysFromEnv(v)
		if err != nil {
			t.Errorf("%q: %v", v, err)
		}

		if got != want {
			t.Errorf("%q read as always=%v", v, got)
		}
	}

	_, err := actionsAlwaysFromEnv("on")
	if err == nil {
		t.Fatal(`EARTH_RE="on" was accepted`)
	}

	for _, want := range []string{EnvRE, `"on"`, "always", "block"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %s: %v", want, err)
		}
	}
}
