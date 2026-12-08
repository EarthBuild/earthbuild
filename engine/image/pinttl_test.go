package image_test

import (
	"testing"
	"time"

	"github.com/EarthBuild/earthbuild/engine/image"
)

// TestThePinWindowIsReadFromTheEnvironment.
//
// An hour unless told otherwise (decided 2026-12-08, after Kiri Forge's
// no-change rebuild came in at 23ms against our 0.68s, of which 0.45s was
// asking registries whether tags had moved). `0` is off. Nonsense reads as off
// rather than as an error: a mistyped duration must not silently buy a window,
// and must not silently keep the default one either.
//
//nolint:paralleltest // t.Setenv, which the runtime refuses in a parallel test
func TestThePinWindowIsReadFromTheEnvironment(t *testing.T) {
	for _, c := range []struct {
		set  string
		want time.Duration
	}{
		{"", time.Hour},
		{"  ", time.Hour},
		{"0", 0},
		{"5m", 5 * time.Minute},
		{"90s", 90 * time.Second},
		{"  2m  ", 2 * time.Minute},
		{"nonsense", 0},
		// A negative window is off, not a window into the past.
		{"-5m", 0},
	} {
		t.Setenv(image.EnvPinTTL, c.set)

		if got := image.PinTTLFromEnv(); got != c.want {
			t.Errorf("%q gave %v, want %v", c.set, got, c.want)
		}
	}
}
