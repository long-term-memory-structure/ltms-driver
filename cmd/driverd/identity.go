package main

import (
	"fmt"
	"io"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// This file is THE SEAM: the one place cmd/driverd asks internal/ident who this
// process is, and the reason `go list -deps ./cmd/driverd` now names
// github.com/long-term-memory-structure/ltms-driver/internal/ident at all.
//
// The invariant it implements, stated as an invariant rather than a wish:
//
//	driverd holds a real Identity and a real Claim for its process lifetime,
//	obtained from ident.Open against a root an ELEVATED INSTALLER wrote — and
//	it REFUSES TO START otherwise.
//
// ⛔ THERE IS NO THIRD START-UP STATE. "No identity, proceed anyway" is not in
// the specification and there is no flag, no environment variable and no
// driver.json field that produces it. The identity design: "No
// identity/install.json ⟹ fatal start error naming the installer. Not a cue to
// mint one." A fatal start error that can be turned off is not a fence; it is a
// message.

// openIdentity assembles the Expectation from driver.json and opens the install
// root.
//
// ★ THE EXPECTATION IS ASSEMBLED HERE AND NOT IN internal/config, and that is
// ident's own design decision rather than a preference of this file:
// Expectation's comment says it is "PASSED IN rather than read, so
// internal/ident acquires no internal import and stays a leaf … a
// config.Config method returning an ident type would give internal/config an
// internal import and turn the leaf claim false." cmd/driverd is where the two
// packages are allowed to know about each other, so cmd/driverd is where the
// value is built.
//
// ⚠ THE ISSUER SELECTOR IS SPENT TWICE AND THAT IS ONE FACT, NOT TWO COPIES.
// cfg.Identity.Issuer picks the client (NewIssuer) and is also the Selector
// Open holds against the root-owned record's principal.authority. One variable,
// read twice in one expression; there is nowhere for the two to drift apart.
func openIdentity(cfg *config.Config) (ident.Identity, ident.Claim, error) {
	iss, err := ident.NewIssuer(cfg.Identity.Issuer)
	if err != nil && cfg.Identity.Issuer == "" {
		// ★ NO ISSUER AT ALL IS A ROOT THE INSTALLER NEVER MADE: `make install`
		// writes driver.json's identity block, so a root without one is the
		// source tree, an empty directory, or a root before its install. The
		// refusal names the step that was skipped.
		return nil, nil, fmt.Errorf("driver.json identity.issuer: %w. %s has no driver.json with an "+
			"identity block, so it is not an install root: `make install ROOT=<root>` makes one (it runs "+
			"cmd/driver-install with sudo and writes driver.json), then start driverd -root <root>",
			err, cfg.Root)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("driver.json identity.issuer: %w", err)
	}
	return ident.Open(cfg.Root, ident.Expectation{
		PrincipalName: cfg.Identity.PrincipalName,
		Selector:      cfg.Identity.Issuer,
		LeaseTTL:      time.Duration(cfg.Identity.LeaseTTL),
	}, iss)
}

// identityBanner prints WHO THIS PROCESS IS, from the identity it was issued.
//
// It is a rendering and not a second source: every value comes off the Identity
// returned by Open, which took them from the root-owned record. Nothing here
// decides anything, and nothing here is compared against anything.
//
// The lease's verdict is rendered from ident's own exported constant rather
// than from a number, because "2" on a banner is a fact about an enum and not
// about this install. Status has no String method in ident and inventing a
// table of names here would be this file defining a vocabulary that package
// owns.
//
// ★ AND IT PRINTS THE LEASE TTL IN FORCE, because nothing else says which value
// is loaded. driver.json's identity.lease_ttl now has a DEFAULT (one hour, and
// for that field alone — see internal/config), and development is expected to
// run a short one. So the number actually in play can come from three places —
// the file, the default, or a deployment nobody here can see — and without this
// line the only way to find out which is to WATCH THE SUBSTRATE AND TIME IT.
// That inference is exactly the one that must not be available: a broken expiry
// and a reachable authority look identical from the outside, so an observer
// timing the daemon would credit the wrong mechanism. The value is printed and
// the mechanism is proved separately, by the fake-clock test at one hour.
//
// ⚠ IT IS DERIVED FROM THE MINTED LEASE, NOT RE-READ FROM THE CONFIG, and that
// is the point rather than a shortcut. ident.Open mints the boot lease as
// CheckedAt = now, ExpiresAt = now + the CAPTURED Expectation.LeaseTTL, so the
// difference is that captured duration exactly. Re-reading cfg here would print
// what this process INTENDED to pass to Open; this prints what Open actually
// took, which is the value every later refresh is measured against — and it
// stays one fact rather than becoming a second copy that can disagree.
//
// The banner runs once, at boot, immediately after Open and before anything
// calls Reverify, so the lease it reads is always that boot lease.
func identityBanner(w io.Writer, id ident.Identity, claim ident.Claim) {
	rec := id.Record()
	info := id.Issuer()
	_, pid, since := claim.Holder()

	verdict := "valid"
	if info.Lease.Status == ident.StatusUnreachable {
		verdict = "UNREACHABLE — running on the lease TTL, not on an answer"
	}

	fmt.Fprintf(w, `  install     %s
  principal   %s  (%s)  issued by %s
  authority   %s  lease %s until %s
  lease ttl   %s  in force for this process; a restart is how it changes
  claim       %s  pid %d, held since %s

`,
		rec.InstallID,
		rec.Principal.Name, rec.Principal.ID, rec.IssuedBy,
		info.Ref, verdict, info.Lease.ExpiresAt.Format(time.RFC3339),
		info.Lease.ExpiresAt.Sub(info.Lease.CheckedAt),
		ident.MutableDir(rec.Root), pid, since.Format(time.RFC3339))
}
