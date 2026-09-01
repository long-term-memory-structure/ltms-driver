package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ⛔⛔ THE IDENTITY BLOCK'S DEFAULTS, WHICH ARE NOT ONE RULE FOR THREE FIELDS.
//
// This package had no test file before C7. It acquires one here because a
// DEFAULT IS A DECISION — it decides what an absent key means — and a decision
// with no test is a decision nobody can find later. The thing being fenced is
// not "does 1h come out"; it is THE SPLIT: lease_ttl is a tolerance and gets a
// default, principal_name and issuer are identity and never will, and a
// successor tidying this into symmetry is the failure these tests exist to
// stop.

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

// The default round-trips through the file the substrate writes. Save marshals
// the Duration back as a string, so a config written out and read in again does
// not turn an hour into a nanosecond count.
func TestTheDefaultSurvivesSaveAndLoad(t *testing.T) {
	root := t.TempDir()
	cfg := Default(root)
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save: %v", err)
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
