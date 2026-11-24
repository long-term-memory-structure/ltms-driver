package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// ⛔⛔ THE IDENTITY BLOCK'S DEFAULTS, WHICH ARE NOT ONE RULE FOR THREE FIELDS.
//
// This package had no test file before the lease-TTL change. It acquires one
// here because a DEFAULT IS A DECISION — it decides what an absent key means —
// and a decision with no test is a decision nobody can find later. The thing
// being fenced is not "does 1h come out"; it is THE SPLIT: lease_ttl is a
// tolerance and gets a default, principal_name and issuer are identity and
// never will, and a successor tidying this into symmetry is the failure these
// tests exist to stop.

// writeConfig lays out a root with a driver.json containing exactly the given
// body, and no secrets file. Load tolerates a missing secrets file, so the only
// variable is the JSON.
func writeConfig(t *testing.T, body string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "driver.json"), []byte(body), 0o600); err != nil {
		t.Fatalf("writing driver.json: %v", err)
	}
	return root
}

// ★ THE POLICY FIELD TAKES A DEFAULT, AND IT IS AN HOUR.
//
// The three cases are the three things "nobody said" can look like on disk, and
// they must agree: no driver.json at all, a driver.json with no identity block,
// and an identity block that names the other two fields but not this one. The
// third is the one that matters — a partial block is how an operator actually
// writes this file, and a default that only survived a wholly absent block
// would be a default nobody ever gets.
func TestLeaseTTLDefaultsToAnHourWhenNobodySaid(t *testing.T) {
	for _, c := range []struct {
		name string
		root func(t *testing.T) string
	}{
		{"no driver.json at all", func(t *testing.T) string { return t.TempDir() }},
		{"a driver.json with no identity block", func(t *testing.T) string {
			return writeConfig(t, `{"listen": "127.0.0.1:9999"}`)
		}},
		{"an identity block that names the other two fields only", func(t *testing.T) string {
			return writeConfig(t, `{"identity": {"principal_name": "driver-uspcs", "issuer": "local"}}`)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg, err := Load(c.root(t))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got, want := time.Duration(cfg.Identity.LeaseTTL), time.Hour; got != want {
				t.Errorf("identity.lease_ttl = %v, want %v. An absent tolerance is not the same "+
					"as a tolerance of zero, and zero is the one value that mints a lease which "+
					"has already expired", got, want)
			}
		})
	}

	// The instrument's own zero: Default() is what Load fills from, and if it
	// stopped naming the field every case above would still have to pass
	// through it. Naming the constant here rather than the literal keeps this
	// from being a second place the number is spelled.
	if got := Default(t.TempDir()).Identity.LeaseTTL; got != defaultLeaseTTL {
		t.Errorf("Default().Identity.LeaseTTL = %v, want %v", got, defaultLeaseTTL)
	}
	if time.Duration(defaultLeaseTTL) <= 0 {
		t.Fatalf("defaultLeaseTTL is %v — a non-positive default is refused by ident.Open, so "+
			"every case above would be testing a start error", defaultLeaseTTL)
	}
}

// ⛔ AND THE OTHER TWO FIELDS STILL HAVE NO DEFAULT. Their zero MEANS "nobody
// said", and ident.Open turns that into a fatal start error naming the file. A
// default principal_name is this process choosing part of an identity it is
// forbidden to issue; a default issuer is an authority nobody named.
//
// This is the arm that fails if a successor "restores consistency".
func TestTheIdentityFieldsAreNeverDefaulted(t *testing.T) {
	for _, c := range []struct {
		name string
		root func(t *testing.T) string
	}{
		{"no driver.json at all", func(t *testing.T) string { return t.TempDir() }},
		{"a driver.json with no identity block", func(t *testing.T) string {
			return writeConfig(t, `{"listen": "127.0.0.1:9999"}`)
		}},
		{"an identity block naming only the tolerance", func(t *testing.T) string {
			return writeConfig(t, `{"identity": {"lease_ttl": "15m"}}`)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg, err := Load(c.root(t))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Identity.PrincipalName != "" {
				t.Errorf("identity.principal_name defaulted to %q. This process would be choosing "+
					"part of an identity it is forbidden to issue", cfg.Identity.PrincipalName)
			}
			if cfg.Identity.Issuer != "" {
				t.Errorf("identity.issuer defaulted to %q — an authority nobody named", cfg.Identity.Issuer)
			}
		})
	}
}

// The operator's value WINS, and an explicit zero survives to be refused.
//
// ★★ THIS IS WHAT KEEPS THE DEFAULT FROM BECOMING A SECOND DECIDER. A default
// applied before validation changes what a zero arriving at the validator
// means, so the zero has to still get there: `"lease_ttl": "0s"` overwrites the
// default like any other value, reaches ident.Expectation.validate(), and is
// refused THERE. Nothing in this package decides whether a value is usable.
func TestAnOperatorValueOverridesTheDefaultIncludingAnExplicitZero(t *testing.T) {
	for _, c := range []struct {
		name string
		body string
		want time.Duration
	}{
		{"a shorter development tolerance", `{"identity": {"lease_ttl": "5s"}}`, 5 * time.Second},
		{"a longer one", `{"identity": {"lease_ttl": "12h"}}`, 12 * time.Hour},
		{"the same value the default would have given", `{"identity": {"lease_ttl": "1h"}}`, time.Hour},
		{"AN EXPLICIT ZERO, which must reach ident and be refused there", `{"identity": {"lease_ttl": "0s"}}`, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg, err := Load(writeConfig(t, c.body))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := time.Duration(cfg.Identity.LeaseTTL); got != c.want {
				t.Errorf("identity.lease_ttl = %v, want %v", got, c.want)
			}
		})
	}
}

// ⚠ THE STRING FORM IS THE POINT, and the default must not have quietly made a
// bare number survivable. A `"lease_ttl": 12` unmarshalled into a duration is
// TWELVE NANOSECONDS: it parses, it is not zero, and it produces a lease that
// expired before Open returned. It is refused at the codec, before any default
// or validator can see it.
func TestABareNumberIsStillRefusedAndDoesNotFallBackToTheDefault(t *testing.T) {
	_, err := Load(writeConfig(t, `{"identity": {"lease_ttl": 12}}`))
	if err == nil {
		t.Fatal("a bare number was accepted as a duration — twelve NANOSECONDS, silently")
	}
	if !strings.Contains(err.Error(), "NANOSECONDS") {
		t.Errorf("the refusal does not say what is wrong: %v", err)
	}
}

// The default round-trips through the file. The Duration marshals back as a
// STRING, so a config written out and read in again does not turn an hour into
// a nanosecond count.
//
// ⚠ IT USED TO CALL Config.Save() AND THAT FUNCTION IS GONE — the mutable-half
// change deleted it (see config.go, where the reason is written down: a writer
// aimed at the immutable half, at a file with a different owner, with no
// production caller). BOTH ARMS ARE UNCHANGED: lease_ttl is still asserted to
// be the string "1h0m0s" ON DISK, and Load must still read it back as an hour.
// What changed is only WHO produced the bytes — this test now marshals the same
// json.MarshalIndent output Save produced and writes it itself, because the
// property under test is the CODEC's, never the writer's.
func TestTheDefaultSurvivesAWriteAndLoad(t *testing.T) {
	root := t.TempDir()
	cfg := Default(root)
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("marshalling the default: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "driver.json"), append(out, '\n'), 0o600); err != nil {
		t.Fatalf("writing it: %v", err)
	}

	b, err := os.ReadFile(filepath.Join(root, "driver.json"))
	if err != nil {
		t.Fatalf("reading it back: %v", err)
	}
	var raw struct {
		Identity struct {
			LeaseTTL any `json:"lease_ttl"`
		} `json:"identity"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf("decoding: %v", err)
	}
	if got, ok := raw.Identity.LeaseTTL.(string); !ok || got != "1h0m0s" {
		t.Errorf("lease_ttl was written as %#v, want the string \"1h0m0s\"", raw.Identity.LeaseTTL)
	}

	back, err := Load(root)
	if err != nil {
		t.Fatalf("Load after Save: %v", err)
	}
	if got, want := time.Duration(back.Identity.LeaseTTL), time.Hour; got != want {
		t.Errorf("after a round trip identity.lease_ttl = %v, want %v", got, want)
	}
}

// ---------------------------------------------------------------------------
// ⓪ THE SEAM INVARIANT, THIS PACKAGE'S HALF.
// ---------------------------------------------------------------------------

// TestTheDefaultsAreBuildable is an acceptance item of the mutable-half change,
// and it is a test about a LAYOUT rather than about two strings.
//
// ⛔ WHAT IT REPLACES IS THE POINT. Default() used to return <root>/store and
// <root>/workspace — the memory design's on-disk layout, at the top of a root
// that is root:root 0755, which the substrate can neither create in nor unlink
// in. Those defaults COULD NOT BE BOOTED, and nothing said so: every real start
// overrode both from driver.json, so the failure had no population and no test
// could acquire one. This is that population, manufactured by asking the
// question the boot never gets to ask.
//
// ★ AND IT COMPARES AGAINST ident.MutableDir RATHER THAN AGAINST "var".
// A literal here would pass against a Default() that had drifted to its own
// second copy of the name; comparing against the address the INSTALLER uses is
// what makes this an agreement between two parties instead of this file
// agreeing with itself.
func TestTheDefaultsAreBuildable(t *testing.T) {
	const root = "/opt/driver/dev"
	mutable := ident.MutableDir(root)
	cfg := Default(root)

	for _, c := range []struct {
		field string
		got   string
	}{
		{"StoreDir", cfg.StoreDir},
		{"Workspace", cfg.Workspace},
	} {
		rel, err := filepath.Rel(mutable, c.got)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Errorf("Default(%q).%s = %q, which is NOT under the mutable half %q (rel=%q err=%v)\n"+
				"  — the installer creates exactly one writable directory and this is a path the "+
				"substrate writes to at runtime, so a default outside it is a shipped configuration "+
				"that cannot boot", root, c.field, c.got, mutable, rel, err)
		}
	}

	// ⚠ AND THE OLD SEATING IS NAMED, so that a revert is caught by this arm
	// rather than by an operator. filepath.Join(root, "store") is exactly what
	// this function returned before the mutable-half change.
	if cfg.StoreDir == filepath.Join(root, "store") || cfg.Workspace == filepath.Join(root, "workspace") {
		t.Errorf("the defaults are back at the top of the install root (%q, %q) — that is the memory design's layout "+
			"tree, and cmd/driver-install owns that directory root:root 0755", cfg.StoreDir, cfg.Workspace)
	}
}

// TestLoadKeepsARelativeConfigPathRelativeToTheRoot is the other half, and it
// is why the guard in cmd/driverd exists at all: driver.json's store_dir is the
// OPERATOR's string, Load resolves it against the install root, and NOTHING in
// this package refuses one that lands outside the mutable half.
//
// ⛔ It asserts the CURRENT, deliberate behaviour rather than a wish. Load is
// not the place to refuse — a config package that refused a path would be a
// second, stricter verdict on the far side of a seam from the boot that owns
// it — so this test pins the fact that an un-migrated "run/store" still loads
// cleanly, which is precisely the state requireInsideMutableHalf is for.
func TestLoadKeepsARelativeConfigPathRelativeToTheRoot(t *testing.T) {
	root := writeConfig(t, `{"store_dir": "run/store", "workspace": "run/workspace"}`)
	cfg, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got, want := cfg.StoreDir, filepath.Join(root, "run", "store"); got != want {
		t.Errorf("store_dir resolved to %q, want %q", got, want)
	}
	if got, want := cfg.Workspace, filepath.Join(root, "run", "workspace"); got != want {
		t.Errorf("workspace resolved to %q, want %q", got, want)
	}
	// The finding stated as an assertion: this package accepts it.
	if !strings.HasPrefix(cfg.StoreDir, filepath.Join(root, "run")) {
		t.Fatal("the fixture no longer produces the un-migrated state this test is about")
	}
}
