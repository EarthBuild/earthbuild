package image

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Pins remembers what a mutable reference resolved to, between builds.
//
// **A build with nothing to do is almost entirely this.** `plan` is 0.664s of a
// 0.69s no-op `+earthly`, and all of it is one token exchange and one manifest
// fetch per reference, before a single step runs (E550, E703). Two builds a
// minute apart get the same answers, and nothing remembered them: the token
// cache is per process and dies with it.
//
// On disk beside the challenges, which is where "who issues tokens for this
// registry" already lives (E535) and for the same reason - it is a property of
// the machine rather than of one build. Unlike a token this is not a credential:
// it is a digest a registry published, so it can be written down.
//
// **The window is the whole of the trade.** A tag that moves is not noticed
// until the pin expires, which changes which image a build gets - so the
// default is an hour and not forever, and `latest`, the tag that exists to
// move, is never remembered at all.
type Pins struct {
	dir string
	ttl time.Duration
}

// NewPins remembers pins under dir for ttl. A ttl of zero is off: it neither
// reads nor writes, so turning the setting off turns the behaviour off.
//
// **An empty dir is nowhere, not here.** The caller passes wherever the image
// cache is and falls back to "" when it cannot work that out;
// `filepath.Join("", "pins")` is the relative path `pins`, so taking it would
// create a directory wherever the build was started - which is somebody's
// repository. Nowhere to live means off.
func NewPins(dir string, ttl time.Duration) *Pins {
	if dir == "" {
		return &Pins{}
	}

	return &Pins{dir: filepath.Join(dir, "pins"), ttl: ttl}
}

// Get is what this reference resolved to within the window, if anything did.
func (p *Pins) Get(ref, platform string) (string, bool) {
	if p == nil || p.ttl <= 0 || p.dir == "" || namesLatest(ref) {
		return "", false
	}

	b, err := os.ReadFile(p.at(ref, platform))
	if err != nil {
		return "", false
	}

	// `digest\nunix-seconds`. Written by this engine, so anything else is a
	// file that is not ours and is ignored rather than repaired.
	to, when, ok := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if !ok || to == "" {
		return "", false
	}

	secs, err := strconv.ParseInt(strings.TrimSpace(when), 10, 64)
	if err != nil {
		return "", false
	}

	// **Measured from when it was written, not from when it is read.** The
	// window belongs to the answer's age; reading it does not make it younger.
	if time.Since(time.Unix(secs, 0)) > p.ttl {
		return "", false
	}

	return to, true
}

// Put records what a reference resolved to, best effort.
//
// A pin that could not be written costs the round trip it would have saved next
// time and nothing else, which is what happened before any of this existed.
func (p *Pins) Put(ref, platform, to string) {
	if p == nil || p.ttl <= 0 || p.dir == "" || to == "" || namesLatest(ref) {
		return
	}

	err := os.MkdirAll(p.dir, 0o750)
	if err != nil {
		return
	}

	_ = os.WriteFile(p.at(ref, platform),
		[]byte(to+"\n"+strconv.FormatInt(time.Now().Unix(), 10)+"\n"), 0o600)
}

// namesLatest reports a reference to `latest`, written or implied. One that
// cannot be parsed counts too: nothing is remembered about what is not
// understood.
func namesLatest(ref string) bool {
	r, err := ParseRef(ref)

	return err != nil || (r.Digest == "" && r.Tag == "latest")
}

// at is where one reference's pin lives.
//
// **Keyed on the pair.** The same tag on two platforms names two manifests, and
// collapsing them would pin one platform's image for both.
func (p *Pins) at(ref, platform string) string {
	sum := sha256.Sum256([]byte(ref + "\x00" + platform))

	return filepath.Join(p.dir, hex.EncodeToString(sum[:]))
}

// EnvPinTTL is how long a resolved reference may be reused without asking the
// registry again.
//
// A Go duration - `5m`, `90s`. Unset or blank is DefaultPinTTL. Zero, negative
// or unparseable is off: a mistyped setting must not quietly buy a window, nor
// quietly keep the default one.
//
// What it buys: of a 0.68s no-change rebuild on three tagged bases, 0.45s was
// asking whether the tags had moved; with a window it is 0.22s. Kiri Forge,
// which does not ask, answers in 23ms.
const EnvPinTTL = "EARTH_PIN_TTL"

// DefaultPinTTL is the window when none is set. Decided 2026-12-08: an hour, and
// never for `latest` (see namesLatest).
const DefaultPinTTL = time.Hour

// PinTTLFromEnv reads EnvPinTTL. Anything that is not a positive duration is
// off, because a mistyped setting must not quietly buy a staleness window.
func PinTTLFromEnv() time.Duration {
	set := strings.TrimSpace(os.Getenv(EnvPinTTL))
	if set == "" {
		return DefaultPinTTL
	}

	d, err := time.ParseDuration(set)
	if err != nil || d <= 0 {
		return 0
	}

	return d
}
