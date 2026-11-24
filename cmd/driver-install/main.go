// Command driver-install is the ELEVATED INSTALLER: the party with exposure
// that ISSUES this installation's identity, which the substrate is forbidden to
// issue for itself.
//
//	driver-install -root /opt/driver/alpha \
//	  -account uspcs -principal uspcs -operator-group driver-operators \
//	  -issuer local -prompt prompts/main.md \
//	  -origin 'chrome-extension://<id>' -origin 'https://ui.example' \
//	  -profile generic=generic
//
// ⛔ IT IS A GO COMMAND AND NOT A SHELL SCRIPT — an operator decision, and the
// reason binds the design rather than the taste. identity/install.json's schema
// is already defined ONCE, by ident.InstallRecord and its json tags. A shell
// installer composing that JSON by hand would be a SECOND CONTENT-BEARING
// DEFINITION of it: a place the two can disagree the day a field is added, and
// the disagreement would surface as a daemon that refuses to start with a
// message about a schema. This command imports internal/ident, marshals through
// the same struct ident.Open unmarshals, and mints the InstallID with
// ident.NewUUID. One definition, two directions.
//
// ⛔⛔ AND NOTHING THE SUBSTRATE RUNS MAY REACH THIS CODE. The InstallID is
// minted "by the elevated installer, once" and never reused (the identity
// design); an identity a process minted for itself has nobody behind it but
// that process.
// Being a SEPARATE BINARY is what makes that structural rather than
// disciplinary — a main package cannot be imported at all — and
// prohibitions_test.go asserts it at the entry point, from the toolchain's own
// dependency closure, rather than at the spelling of an import line.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
)

// stringList is a repeatable flag. Repeatable rather than comma-separated
// because an Origin can contain a comma and an operator should never have to
// know whether this one does.
type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, " ") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// profileMap is the repeatable -profile name=role flag.
type profileMap map[string]string

func (m profileMap) String() string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return strings.Join(out, " ")
}

func (m profileMap) Set(v string) error {
	name, role, ok := strings.Cut(v, "=")
	if !ok || name == "" || role == "" {
		return fmt.Errorf("want name=role, got %q", v)
	}
	if prev, dup := m[name]; dup {
		return fmt.Errorf("profile %q is already mapped to %q; a set with two answers for one "+
			"name is not a set", name, prev)
	}
	m[name] = role
	return nil
}

func main() {
	fs := flag.NewFlagSet("driver-install", flag.ExitOnError)
	in := inputs{profiles: profileMap{}}
	origins := stringList{}

	fs.StringVar(&in.root, "root", "", "the install root to build")
	fs.StringVar(&in.account, "account", "", "the OS account the substrate runs as")
	fs.StringVar(&in.principal, "principal", "", "the name the record's principal carries; held to -account's")
	fs.StringVar(&in.operatorGroup, "operator-group", "", "the OS group whose members are operators")
	fs.StringVar(&in.issuer, "issuer", "", `which authority issued the account: "local" or "ad"`)
	fs.StringVar(&in.promptFile, "prompt", "", "source file for identity/prompts/main.md")
	fs.StringVar(&in.adoptedHead, "adopted-head", "", "the dag head this install adopts; empty for a fresh store")
	fs.Var(&origins, "origin", "an entry in the CLOSED CORS allow-list: one http or https origin as a browser sends it, or a Chrome extension's origin, chrome-extension://<id>; repeatable, may be given none")
	fs.Var(profileMap(in.profiles), "profile", "a spawn profile as name=role; repeatable, may be given none")

	if err := fs.Parse(os.Args[1:]); err != nil {
		fail(err)
	}
	in.origins = origins

	// ⛔ THE GATE, BEFORE ANYTHING IS CREATED, so that a mistaken run creates
	// nothing at all. The decision itself is requireElevated, in install.go,
	// because a condition written here would be one no test can reach.
	if err := requireElevated(os.Geteuid()); err != nil {
		fail(err)
	}

	p, err := resolve(in)
	if err != nil {
		fail(err)
	}
	if err := create(p); err != nil {
		fail(err)
	}
	if err := verifyModes(p); err != nil {
		fail(err)
	}
	if err := applyOwnership(p); err != nil {
		fail(err)
	}
	if err := verifyOwnership(p); err != nil {
		fail(err)
	}
	report(os.Stdout, p)
}

// fail names the door and exits. Every refusal in this command is a distinct
// wrapped sentinel, so the message a reader gets says which one they hit.
func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
