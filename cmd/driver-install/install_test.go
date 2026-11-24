package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// ⚠⚠ NOTHING IN THIS FILE CALLS t.Parallel, AND THAT IS DELIBERATE. The umask
// is process-global and one test in this package moves it (see
// umask_unix_test.go); a parallel sibling creating a file while it is moved
// would get a mode nobody asked for, intermittently.

// ---------------------------------------------------------------------------
// The fixture: an install for THIS MACHINE'S OWN ACCOUNT.
// ---------------------------------------------------------------------------

// fixture is a complete, valid set of inputs pointed at a temporary root.
//
// ★ IT INSTALLS FOR THE ACCOUNT THE TEST IS RUNNING AS, and that is what makes
// the seam test below possible: ident.Open asks the LIVE local authority who
// this process is running as and compares the answer against the record, so the
// only account whose record this process can open is its own.
type fixture struct {
	in     inputs
	root   string
	user   *user.User
	group  *user.Group
	prompt []byte
}

func newFixture(t *testing.T) fixture {
	t.Helper()

	// By uid, not by name and not by user.Current(): this is the same account
	// ident's Resolve will look up at Open, and it must be the same record.
	u, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		t.Fatalf("this machine's account database has no record for uid %d, so there is no account "+
			"to install for and no account ident.Open could resolve: %v", os.Getuid(), err)
	}
	g, err := user.LookupGroupId(u.Gid)
	if err != nil {
		t.Fatalf("this machine's account database has no record for gid %s, and the operator group "+
			"has to be a group that EXISTS or the installer refuses: %v", u.Gid, err)
	}

	prompt := []byte("# disposition override, from the test fixture\n")
	promptFile := filepath.Join(t.TempDir(), "main.md")
	if err := os.WriteFile(promptFile, prompt, 0o644); err != nil {
		t.Fatalf("writing the fixture's prompt source: %v", err)
	}

	root := t.TempDir()
	selector, err := ident.AuthorityLocal.MarshalText()
	if err != nil {
		t.Fatalf("AuthorityLocal has no on-disk form: %v", err)
	}

	return fixture{
		root:   root,
		user:   u,
		group:  g,
		prompt: prompt,
		in: inputs{
			root:          root,
			account:       u.Username,
			principal:     u.Username,
			operatorGroup: g.Name,
			// DERIVED from ident's own codec. A "local" typed here would be a
			// fourth place that string is spelled, and this test would then be
			// asserting agreement between two copies it made itself.
			issuer:      string(selector),
			promptFile:  promptFile,
			origins:     []string{"chrome-extension://aaaabbbbccccddddeeeeffffgggghhhh", "https://ui.example"},
			profiles:    map[string]string{"generic": "generic", "research": "research"},
			adoptedHead: "",
		},
	}
}

// install runs the two UNPRIVILEGED stages and fails the test on either.
func (f fixture) install(t *testing.T) *plan {
	t.Helper()
	p, err := resolve(f.in)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if err := create(p); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := verifyModes(p); err != nil {
		t.Fatalf("verifyModes: %v", err)
	}
	return p
}

// ---------------------------------------------------------------------------
// ① THE LAYOUT: the modes and owners of the split root.
// ---------------------------------------------------------------------------

// ★ THE EXPECTATIONS BELOW ARE WRITTEN OUT AS DIGITS ON PURPOSE, and this is
// the one place in this package where that is right.
//
// no_literal_restatement forbids restating a value the code already defines,
// because a value written twice can disagree with itself. But a test that
// derived its expectations from the constants under test would assert only that
// the code equals itself — the tautology, not the specification. These four
// numbers are the design's own stated verification, written down before the
// code and kept here as digits:
//
//	stat -c '%n %U %a' <root> <root>/identity <root>/identity/install.json <root>/identity/prompts
//	  ->  root 755 · root 755 · root 644 · root 755
//
// plus var/ at <account>:<operator-group> 0710 from the layout block. So this table
// is the INDEPENDENT witness, and a change to modeImmutableDir turns it red,
// which is what it is for.
func TestTheLayoutCarriesTheOwnersAndModesTheIdentityDesignStates(t *testing.T) {
	f := newFixture(t)
	p := f.install(t)

	uid, err := strconv.Atoi(f.user.Uid)
	if err != nil {
		t.Fatalf("this account's uid %q is not a number: %v", f.user.Uid, err)
	}
	operatorGID, err := strconv.Atoi(f.group.Gid)
	if err != nil {
		t.Fatalf("the fixture group's gid %q is not a number: %v", f.group.Gid, err)
	}

	want := []struct {
		rel      string
		dir      bool
		mode     fs.FileMode
		uid, gid int
	}{
		{"", true, 0o755, 0, 0},
		{"identity", true, 0o755, 0, 0},
		{"identity/install.json", false, 0o644, 0, 0},
		{"identity/prompts", true, 0o755, 0, 0},
		{"identity/prompts/main.md", false, 0o644, 0, 0},
		{"var", true, 0o710, uid, operatorGID},
	}

	// ⚠ The instrument checks itself first: the plan and the specification must
	// cover the same set of paths. A plan that had silently dropped var/ would
	// otherwise leave this table's last row asserting nothing about it, because
	// the loop below reads the FILESYSTEM and the filesystem has no opinion
	// about a path nobody planned.
	if len(p.entries) != len(want) {
		var got []string
		for _, e := range p.entries {
			got = append(got, e.path)
		}
		t.Fatalf("the plan has %d entries and the identity design's layout has %d rows: %v", len(p.entries), len(want), got)
	}

	for _, w := range want {
		path := filepath.Join(f.root, w.rel)
		fi, err := os.Stat(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		if fi.IsDir() != w.dir {
			t.Errorf("%s: directory=%v, the identity design says directory=%v", path, fi.IsDir(), w.dir)
		}
		if got := fi.Mode().Perm(); got != w.mode {
			t.Errorf("%s: mode %#o, the identity design says %#o", path, got, w.mode)
		}

		// The OWNER arms of the plan, checked against the plan rather than
		// against the filesystem — the chown that would make them true on disk
		// is the privileged stage and it has not run. Asserting the filesystem's
		// owner here would be asserting that this test's own uid is 0.
		var planned *entry
		for i := range p.entries {
			if p.entries[i].path == path {
				planned = &p.entries[i]
			}
		}
		if planned == nil {
			t.Errorf("%s is in the identity design's layout and NOT in the plan", path)
			continue
		}
		if planned.uid != w.uid || planned.gid != w.gid {
			t.Errorf("%s: the plan owns it %d:%d, the identity design says %d:%d", path, planned.uid, planned.gid, w.uid, w.gid)
		}
	}
}

// ★ 0710 SPELLED AS ITS THREE MECHANISMS rather than as a number, because the
// number is not the point: the operator group must be able to TRAVERSE var/,
// reaching an entry by name, and must NOT be able to LIST it. The 0700
// uspcs:uspcs of an earlier version of the identity design is the version that
// reads almost the same and locks the operator's own CLI out of the socket — a
// defect. A mutation to 0700 or to 0750 fails a different arm here, so the two
// are distinguishable at the point of observation.
func TestRunTraversesWithoutListing(t *testing.T) {
	f := newFixture(t)
	f.install(t)

	fi, err := os.Stat(ident.MutableDir(f.root))
	if err != nil {
		t.Fatalf("var/ was not created, and ident.Open REFUSES to start without it: %v", err)
	}
	m := fi.Mode().Perm()

	for _, c := range []struct {
		bit  fs.FileMode
		want bool
		why  string
	}{
		{0o100, true, "the substrate must traverse its own runtime directory"},
		{0o200, true, "the substrate writes var/lease.json and var/uspcs.lock"},
		{0o400, true, "the substrate lists its own runtime directory"},
		{0o010, true, "★ the OPERATOR GROUP must TRAVERSE var/ to reach an entry under it by name — this is the bit an earlier version's 0700 dropped, a defect"},
		{0o040, false, "★ the operator group must NOT LIST var/: 0710 is traverse-without-list, and read here would enumerate the substrate's runtime state"},
		{0o020, false, "the operator group must not write the substrate's runtime directory"},
		{0o001, false, "no bit for other: the fence is the group"},
		{0o002, false, "no bit for other"},
		{0o004, false, "no bit for other"},
	} {
		if got := m&c.bit != 0; got != c.want {
			t.Errorf("var/ is %#o: bit %#o is %v, want %v — %s", m, c.bit, got, c.want, c.why)
		}
	}
}

// ⚠ THE UMASK'S OTHER HALF, and it is the arm that kills a deleted os.Chmod on
// every platform.
//
// os.MkdirAll does NOT change the mode of a directory that already exists, and
// os.WriteFile applies its perm argument only when it CREATES the file. So a
// second install over paths that already carry the wrong mode is the case where
// the create-time mode argument is guaranteed to do nothing at all, and only
// the explicit chmod can be the reason the modes come out right.
//
// The ident.Open change's defect was the same mechanism seen from the other
// side: its 0600 fixtures were really 0644 because os.WriteFile's mode passed
// through the umask, so two negative arms were green over a population of zero.
func TestCreateCorrectsModesThatAreAlreadyWrong(t *testing.T) {
	f := newFixture(t)
	p, err := resolve(f.in)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}

	// Lay the whole tree down wide open, before create runs.
	for _, e := range p.entries {
		if e.dir {
			if err := os.MkdirAll(e.path, 0o777); err != nil {
				t.Fatalf("pre-creating %s: %v", e.path, err)
			}
		} else {
			if err := os.WriteFile(e.path, []byte("stale"), 0o666); err != nil {
				t.Fatalf("pre-creating %s: %v", e.path, err)
			}
		}
		if err := os.Chmod(e.path, 0o777); err != nil {
			t.Fatalf("pre-setting %s wide open: %v", e.path, err)
		}
		fi, err := os.Stat(e.path)
		if err != nil {
			t.Fatalf("stat %s: %v", e.path, err)
		}
		// The fixture must actually BE wrong, or this test is a population of
		// zero dressed as a negative arm.
		if fi.Mode().Perm() == e.mode {
			t.Fatalf("%s was pre-set to %#o, which is already what the layout wants — this "+
				"fixture does not construct the case it exists for", e.path, e.mode)
		}
	}

	if err := create(p); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := verifyModes(p); err != nil {
		t.Errorf("create left a path at a mode it did not set. os.MkdirAll ignores the mode of an "+
			"existing directory and os.WriteFile ignores it for an existing file, so the chmod is "+
			"the only thing that could have fixed these: %v", err)
	}
}

// verifyModes must be able to FAIL. A verifier that returns nil over anything
// is the shape that lets every other test in this file read green.
func TestVerifyModesRefusesAModeItDidNotSet(t *testing.T) {
	f := newFixture(t)
	p := f.install(t)

	target := p.entries[len(p.entries)-1] // var/
	if err := os.Chmod(target.path, 0o777); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	err := verifyModes(p)
	if !errors.Is(err, errModeNotAsSet) {
		t.Fatalf("verifyModes returned %v after var/ was widened to 0777, want errModeNotAsSet", err)
	}
	if !strings.Contains(err.Error(), target.path) {
		t.Errorf("the refusal does not name the path it is about: %v", err)
	}
}

// ---------------------------------------------------------------------------
// ② ★★ THE SEAM — two components, one file, opposite directions.
// ---------------------------------------------------------------------------

// ★★★ THE STRONGEST CHECK AVAILABLE WITHOUT ROOT: ident.Open ACCEPTS WHAT THE
// INSTALLER WROTE.
//
// Open is the only real consumer of this file, and it is a hostile one — it
// validates the schema, rejects a zero InstallID, holds driver.json's
// expectation to the record, asks the LIVE local authority who this process is
// running as, and compares that answer against the record's principal on
// authority, name and id. Every one of those is a way for the installer to be
// wrong, and none of them is a way for this test to be wrong on its own.
//
// ⚠ It is also the fence on the decision not to export a Principal constructor
// from ident: the installer builds its Principal with its own user.Lookup and
// ident's issuer builds one with user.LookupId, and nothing in the type system
// holds the two constructions together. This test does — agreeWithResolved runs
// against a live Resolve, so a drift in the "uid:gid" format, in the authority,
// or in the name turns it red here rather than at a customer's first boot.
//
// ⚠ Reach, stated: it covers the LOCAL track, for THIS machine's own account.
// It cannot cover the AD track, which has no client in this tree, and it cannot
// cover an account other than the one the tests run as.
func TestOpenAcceptsWhatTheInstallerWrote(t *testing.T) {
	f := newFixture(t)
	p := f.install(t)

	iss, err := ident.NewIssuer(f.in.issuer)
	if err != nil {
		t.Fatalf("NewIssuer(%q): %v", f.in.issuer, err)
	}
	exp := ident.Expectation{
		PrincipalName: f.in.principal,
		Selector:      f.in.issuer,
		LeaseTTL:      time.Hour,
	}

	id, claim, err := ident.Open(f.root, exp, iss)
	if err != nil {
		t.Fatalf("ident.Open refused the root this installer built, which is the only thing this "+
			"command exists to produce: %v", err)
	}
	defer func() {
		if err := claim.Release(); err != nil {
			t.Errorf("releasing the claim: %v", err)
		}
	}()

	if id.InstallID() != p.record.InstallID {
		t.Errorf("Open read InstallID %s and the installer minted %s", id.InstallID(), p.record.InstallID)
	}
	if id.InstallID().IsZero() {
		t.Error("the InstallID is the zero UUID, which names \"nobody issued this\"")
	}
	got := id.Record()
	if got.OperatorGroup != f.in.operatorGroup {
		t.Errorf("operator_group round-tripped as %q, want %q", got.OperatorGroup, f.in.operatorGroup)
	}
	if !reflect.DeepEqual(got.Origins, f.in.origins) {
		t.Errorf("origins round-tripped as %v, want %v", got.Origins, f.in.origins)
	}
	if !reflect.DeepEqual(got.Profiles, f.in.profiles) {
		t.Errorf("profiles round-tripped as %v, want %v", got.Profiles, f.in.profiles)
	}
	if got.Principal.Name != f.user.Username {
		t.Errorf("principal.name round-tripped as %q, want %q", got.Principal.Name, f.user.Username)
	}
	if got.Schema != ident.RecordSchema {
		t.Errorf("schema round-tripped as %d, want %d", got.Schema, ident.RecordSchema)
	}
}

// The record's BYTES, decoded by the same type that will read them in
// production. Separate from the Open test because Open would refuse a record
// long before a field like issued_by or root could be compared, so a
// marshalling drift in a field nothing validates has no other witness.
func TestTheRecordRoundTripsThroughInstallRecord(t *testing.T) {
	f := newFixture(t)
	p := f.install(t)

	b, err := os.ReadFile(ident.InstallRecordPath(f.root))
	if err != nil {
		t.Fatalf("reading the record back: %v", err)
	}
	var got ident.InstallRecord
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("the record this installer wrote does not parse as an ident.InstallRecord: %v", err)
	}

	// IssuedAt survives json as RFC 3339, which is not the same value as a
	// time.Time with a monotonic reading on it — compared with Equal, and
	// separately, so the rest can use DeepEqual honestly.
	if !got.IssuedAt.Equal(p.record.IssuedAt) {
		t.Errorf("issued_at round-tripped as %v, want %v", got.IssuedAt, p.record.IssuedAt)
	}
	got.IssuedAt, p.record.IssuedAt = time.Time{}, time.Time{}
	if !reflect.DeepEqual(got, p.record) {
		t.Errorf("the record does not survive its own encoding:\n on disk %+v\n planned %+v", got, p.record)
	}
	if p.record.Root != f.root {
		t.Errorf("the record's root is %q and the installer built %q", p.record.Root, f.root)
	}
	if !strings.HasPrefix(p.record.IssuedBy, "installer@") {
		t.Errorf("issued_by is %q; the form is \"installer@<host>\"", p.record.IssuedBy)
	}
}

// ★★ AN EMPTY ALLOW-LIST IS PRESENT, NOT ABSENT — asserted on the BYTES,
// because that is the only place the difference exists.
//
// Measured: `[]string{}` encodes to `[]` and a nil slice encodes to `null`.
// Origins is the CLOSED CORS allow-list, where [] is DENY EVERYTHING and null
// is "nobody said". InstallRecord.clone already carries a fix and a test for
// the same distinction one layer down; this is the producer's half. A DeepEqual
// over decoded values cannot see it, because both forms decode to something a
// Go comparison will call empty.
func TestAnEmptyAllowListIsWrittenPresentAndNotAbsent(t *testing.T) {
	f := newFixture(t)
	f.in.origins = nil
	f.in.profiles = nil
	f.install(t)

	b, err := os.ReadFile(ident.InstallRecordPath(f.root))
	if err != nil {
		t.Fatalf("reading the record back: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf("parsing the record: %v", err)
	}
	for _, c := range []struct{ key, want, why string }{
		{"origins", "[]", "the CLOSED CORS allow-list: [] denies everything, null is \"the installer did not speak\""},
		{"profiles", "{}", "the spawn profile set: {} permits no profile, null is absent"},
	} {
		got, ok := raw[c.key]
		if !ok {
			t.Errorf("the record carries no %q key at all", c.key)
			continue
		}
		if string(got) != c.want {
			t.Errorf("%q was written as %s, want %s — %s", c.key, got, c.want, c.why)
		}
	}
}

// Two installs must not carry one identifier. The InstallID names THIS
// installation and is never reused, so a mint that returned a constant — or a
// zero — would make every install the same install to everything downstream
// that keys on it.
func TestEachResolveMintsAFreshInstallID(t *testing.T) {
	f := newFixture(t)
	first, err := resolve(f.in)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	second, err := resolve(f.in)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if first.record.InstallID == second.record.InstallID {
		t.Errorf("two resolves minted the same InstallID %s", first.record.InstallID)
	}
	if first.record.InstallID.IsZero() || second.record.InstallID.IsZero() {
		t.Error("a minted InstallID is the zero UUID, which is the one value that names \"nobody issued this\"")
	}
}

// ---------------------------------------------------------------------------
// ③ THE REFUSALS. Each is a named path and none of them is a default.
// ---------------------------------------------------------------------------

// ⛔ The identity design: the InstallID is issued ONCE and never reused. A
// second run over a live root would mint a second identity for one
// installation and orphan everything the first one named.
func TestASecondInstallOverALiveRootIsRefused(t *testing.T) {
	f := newFixture(t)
	f.install(t)

	_, err := resolve(f.in)
	if !errors.Is(err, errAlreadyInstalled) {
		t.Fatalf("a second resolve over an installed root returned %v, want errAlreadyInstalled", err)
	}
	if !strings.Contains(err.Error(), ident.InstallRecordPath(f.root)) {
		t.Errorf("the refusal does not name the record that stopped it: %v", err)
	}
}

// -principal against the account database's answer: two copies of one fact,
// fatal on disagreement, message names both. Without it the disagreement is
// found by ident.Open at first boot, where the message is about a mismatch
// nobody can act on any more.
func TestPrincipalIsHeldToTheAccount(t *testing.T) {
	f := newFixture(t)
	f.in.principal = f.user.Username + "-not-this-one"

	_, err := resolve(f.in)
	if !errors.Is(err, errPrincipalDisagrees) {
		t.Fatalf("resolve returned %v for a principal that is not the account's name, want errPrincipalDisagrees", err)
	}
	for _, name := range []string{f.in.principal, f.user.Username} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("the refusal does not name %q, so a reader has to guess which of the two to change: %v", name, err)
		}
	}
	if _, statErr := os.Stat(ident.InstallRecordPath(f.root)); !os.IsNotExist(statErr) {
		t.Error("a refused resolve left a record behind")
	}
}

// ⛔ The AD track is a REFUSAL, not a set of flags for the missing values. A SID
// and an objectGUID are ISSUED identifiers; accepting them on a command line
// would let an operator type what the authority is supposed to say, which is
// self-issuance with an extra step.
func TestTheADTrackIsANamedRefusal(t *testing.T) {
	f := newFixture(t)
	ad, err := ident.AuthorityAD.MarshalText()
	if err != nil {
		t.Fatalf("AuthorityAD has no on-disk form: %v", err)
	}
	f.in.issuer = string(ad)

	_, err = resolve(f.in)
	if !errors.Is(err, errNoAuthorityClient) {
		t.Fatalf("resolve returned %v for the AD selector, want errNoAuthorityClient", err)
	}
	// It says the client is missing in words, not by an internal label (it named "A7").
	if !strings.Contains(err.Error(), "not built") || strings.Contains(err.Error(), "A7") {
		t.Errorf("the refusal does not say in words that the AD client is not built: %v", err)
	}
}

// An unknown selector is ident's own error, not a default and not a local
// string comparison. Decoding through AuthorityKind is what makes the
// installer's accepted set and the record's accepted set one set.
func TestAnUnknownSelectorIsIdentsOwnRefusal(t *testing.T) {
	for _, bad := range []string{"Local", "LOCAL", " local", "", "kerberos"} {
		f := newFixture(t)
		f.in.issuer = bad
		_, err := resolve(f.in)
		switch {
		case bad == "":
			if !errors.Is(err, errMissingInput) {
				t.Errorf("-issuer %q returned %v, want errMissingInput", bad, err)
			}
		default:
			if !errors.Is(err, ident.ErrUnknownAuthority) {
				t.Errorf("-issuer %q returned %v, want ident.ErrUnknownAuthority", bad, err)
			}
		}
	}
}

// The disposition-override rule's subject, failing open: config.SystemPrompt()
// answers "" with a NIL ERROR for a prompt file it cannot read, so an empty
// override is indistinguishable from no override at every call site downstream.
func TestAnEmptyDispositionIsRefused(t *testing.T) {
	f := newFixture(t)
	empty := filepath.Join(t.TempDir(), "main.md")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatalf("writing an empty prompt: %v", err)
	}
	f.in.promptFile = empty

	if _, err := resolve(f.in); !errors.Is(err, errEmptyDisposition) {
		t.Fatalf("resolve returned %v for a zero-byte prompt, want errEmptyDisposition", err)
	}

	f.in.promptFile = filepath.Join(t.TempDir(), "absent.md")
	if _, err := resolve(f.in); !errors.Is(err, errBuild) {
		t.Fatalf("resolve returned %v for a prompt file that does not exist, want errBuild", err)
	}
}

// Every required input, one arm each — deliberately not one loop over one
// field, because a refusal that fired for the WRONG flag would pass a test that
// only asked whether something failed.
func TestEveryRequiredInputIsRefusedWhenEmpty(t *testing.T) {
	for _, c := range []struct {
		flag  string
		blank func(*inputs)
	}{
		{"-root", func(in *inputs) { in.root = "" }},
		{"-account", func(in *inputs) { in.account = "" }},
		{"-principal", func(in *inputs) { in.principal = "" }},
		{"-operator-group", func(in *inputs) { in.operatorGroup = "" }},
		{"-issuer", func(in *inputs) { in.issuer = "" }},
		{"-prompt", func(in *inputs) { in.promptFile = "" }},
	} {
		t.Run(c.flag, func(t *testing.T) {
			f := newFixture(t)
			c.blank(&f.in)
			_, err := resolve(f.in)
			if !errors.Is(err, errMissingInput) {
				t.Fatalf("resolve with %s empty returned %v, want errMissingInput", c.flag, err)
			}
			if !strings.Contains(err.Error(), c.flag) {
				t.Errorf("the refusal does not name %s: %v", c.flag, err)
			}
		})
	}
}

// A group that does not exist is refused: the installer chowns var/ to its gid
// and the install record names it as the operator group, so a group with no gid
// and no members would make a record that names nobody.
func TestAnOperatorGroupThatDoesNotExistIsRefused(t *testing.T) {
	f := newFixture(t)
	f.in.operatorGroup = "driver-operators-that-do-not-exist-4f2a9c"

	_, err := resolve(f.in)
	if !errors.Is(err, errAccountLookup) {
		t.Fatalf("resolve returned %v for a group that does not exist, want errAccountLookup", err)
	}
	if !strings.Contains(err.Error(), f.in.operatorGroup) {
		t.Errorf("the refusal does not name the group: %v", err)
	}
	// ⛔ NO PROPERTY THE TREE DOES NOT HAVE. The API is plain TCP: nothing in it checks a peer's uid, and the group
	// is only recorded and used as var/'s gid. The refusal used to claim that the kernel refuses connect() to any
	// uid outside the group, and then that the group's members "may enter var/ and nothing more". Measured in a
	// container, a member of the group who is not the account cannot list var/ or change its entries, and reads
	// var/store (the user's turns among it) and var/transcripts by path, because the daemon makes them 0755 and 0644.
	for _, claim := range []string{"connect()", "kernel", "nothing more", "only enter", "fence", "socket"} {
		if strings.Contains(err.Error(), claim) {
			t.Errorf("the refusal claims a property the tree does not have (%q): %v", claim, err)
		}
	}
	// What mode 0710 grants the group, and what the daemon's own modes add to it.
	for _, says := range []string{"var/", fmt.Sprintf("mode %04o", modeMutableDir), "by name", "own mode allows",
		"cannot list var/", "var/store", "readable to them", "the account's alone"} {
		if !strings.Contains(err.Error(), says) {
			t.Errorf("the refusal does not say %q, so it does not state what the group can reach: %v", says, err)
		}
	}
	// The words above describe group --x and nothing else; TestRunTraversesWithoutListing pins the bits themselves.
	if g := modeMutableDir.Perm() & 0o070; g != 0o010 {
		t.Errorf("var/'s group bits are %#o and the refusal describes --x (0o010): change the words with the mode", g)
	}
}

func TestAnAccountThatDoesNotExistIsRefused(t *testing.T) {
	f := newFixture(t)
	f.in.account = "uspcs-that-does-not-exist-4f2a9c"
	f.in.principal = f.in.account

	if _, err := resolve(f.in); !errors.Is(err, errAccountLookup) {
		t.Fatalf("resolve returned %v for an account that does not exist, want errAccountLookup", err)
	}
}

// ---------------------------------------------------------------------------
// ④ THE STAGE CUT — what needs root, said out loud and executed anyway.
// ---------------------------------------------------------------------------

// ⛔ applyOwnership IS THE ONE PRIVILEGED STAGE, AND ITS SUCCESS IS NOT TESTED
// HERE. chown to 0:0 is EPERM for every process that is not root, so there is
// no unprivileged way to exercise the success and no way to fake it that is not
// a lie.
//
// What IS executed here is the PATH: the function runs, against a real plan, as
// the test user, and the permission refusal it gets is asserted. A test that
// only said "this needs root" in a comment would leave the code itself
// unexecuted.
//
// The success arm's stage is the LIVE one — the identity design's live check,
// `stat -c '%n %U %a'`, run by the operator against a real install root — and
// the installer re-runs exactly that check itself as verifyOwnership at the end
// of every real install, so the claim is measured somewhere rather than
// asserted nowhere.
func TestOwnershipIsTheStageThatNeedsRoot(t *testing.T) {
	// ⚠ EMPTY POPULATION READS GREEN. Under root every arm below would pass for
	// the wrong reason, so the suite says so rather than skipping: this package
	// is meant to be tested unprivileged, which is the whole point of the stage
	// cut it is testing.
	if os.Geteuid() == rootUID {
		t.Fatalf("this suite is running as uid %d. The arms below assert that the PRIVILEGED stage "+
			"refuses for an ordinary user, and under root they would pass with a population of "+
			"zero. Run go test unprivileged", rootUID)
	}

	f := newFixture(t)
	p := f.install(t)

	err := applyOwnership(p)
	if err == nil {
		t.Fatal("applyOwnership chowned an install root to root:root from an unprivileged process")
	}
	if !errors.Is(err, errBuild) {
		t.Errorf("applyOwnership failed with %v, want it wrapped in errBuild", err)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("applyOwnership failed with %v; the refusal a non-root chown to 0:0 gets is a "+
			"permission error, and a different one means it failed for a reason this test is not "+
			"about", err)
	}

	// And the unprivileged half really did complete: the stage cut is only
	// worth anything if everything on this side of it works without privilege.
	if err := verifyModes(p); err != nil {
		t.Errorf("the unprivileged stages did not leave a complete tree: %v", err)
	}
	if _, err := os.Stat(ident.InstallRecordPath(f.root)); err != nil {
		t.Errorf("the record is not on disk after the unprivileged stages: %v", err)
	}
}

// verifyOwnership must be able to fail too, and on this machine it fails for
// the honest reason: the chown never ran, so every path is still the test
// user's.
func TestVerifyOwnershipRefusesAnOwnerItDidNotSet(t *testing.T) {
	if os.Geteuid() == rootUID {
		t.Fatalf("running as uid %d: this arm asserts that an UNCHOWNED tree is refused, and under "+
			"root the tree would already be root-owned and the arm would measure nothing", rootUID)
	}
	f := newFixture(t)
	p := f.install(t)

	err := verifyOwnership(p)
	if !errors.Is(err, errOwnerNotAsSet) {
		t.Fatalf("verifyOwnership returned %v over a tree that was never chowned, want errOwnerNotAsSet", err)
	}
	if !strings.Contains(err.Error(), "root:root") {
		t.Errorf("the refusal does not name the owner that was expected: %v", err)
	}
}

// ---------------------------------------------------------------------------
// ⑤ The flag surface's own parsing.
// ---------------------------------------------------------------------------

func TestProfileFlagRefusesWhatIsNotAPair(t *testing.T) {
	for _, bad := range []string{"generic", "=generic", "generic=", ""} {
		m := profileMap{}
		if err := m.Set(bad); err == nil {
			t.Errorf("-profile %q was accepted as %v", bad, m)
		}
	}
	m := profileMap{}
	if err := m.Set("generic=generic"); err != nil {
		t.Fatalf("-profile generic=generic: %v", err)
	}
	// A second answer for one name is not a set. Silently keeping the last is
	// the operator's typo becoming the install's policy.
	if err := m.Set("generic=research"); err == nil {
		t.Errorf("-profile accepted two roles for one name: %v", m)
	}
}

// ---------------------------------------------------------------------------
// ⑥ THE ARMS THE MUTATION ROUND FOUND WITH NO POPULATION.
// ---------------------------------------------------------------------------

// ★★ EVERY ARM OF localPrincipal, EXERCISED SYNTHETICALLY — and this test
// exists because the mutation round found four of them green over nothing.
//
// With the decisions inside resolveAccount, they could only be reached by
// pointing the installer at a real account, and a real account never has a
// non-decimal uid, never has an empty username, and is never in zero groups.
// Deleting the empty-group refusal stayed GREEN against the entire suite. The
// answer is not a better test of resolveAccount — it is the cut: the lookup on
// one side, the rules on the other, and the rules taking their subject as an
// argument.
func TestLocalPrincipalRefusesEveryRecordItCannotMirror(t *testing.T) {
	const account, wantName = "uspcs", "uspcs"
	good := &user.User{Username: wantName, Uid: "1000", Gid: "1000"}
	groups := []string{"1000", "1001"}

	for _, c := range []struct {
		name   string
		u      *user.User
		groups []string
		want   error
		why    string
	}{
		{"neither a record nor an error", nil, groups, errAccountLookup,
			"a nil record with a nil error would otherwise become a Principal with an empty name"},
		{"a name that is not -principal's", &user.User{Username: "other", Uid: "1000", Gid: "1000"}, groups, errPrincipalDisagrees,
			"ident.Open holds the record's principal.name to the live authority's answer and refuses to start on a mismatch"},
		{"an empty username", &user.User{Username: "", Uid: "1000", Gid: "1000"}, groups, errPrincipalDisagrees,
			"an empty name cannot equal -principal, which is required to be non-empty"},
		{"a uid that is not decimal", &user.User{Username: wantName, Uid: "S-1-5-21-x", Gid: "1000"}, groups, errAccountLookup,
			"a SID belongs to the AD track; chown cannot take one and this installer builds the POSIX root"},
		{"a gid that is not decimal", &user.User{Username: wantName, Uid: "1000", Gid: "not-a-gid"}, groups, errAccountLookup,
			"principal.id carries the gid as text and ident's canonicalID rejects it at Verify, where the refusal arrives as a VERDICT about the account"},
		{"no group ids at all", good, nil, errAccountLookup,
			"internal/perm reads Groups to decide who is an operator; every account is in at least its primary group, so an empty list is an instrument that did not measure"},
		{"an empty but non-nil group list", good, []string{}, errAccountLookup,
			"same rule, and the nil/empty distinction must not be the reason one of them passes"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := localPrincipal(account, wantName, c.u, c.groups)
			if !errors.Is(err, c.want) {
				t.Fatalf("localPrincipal returned %v, want %v — %s", err, c.want, c.why)
			}
		})
	}

	// ⚠ THE POSITIVE ARM. Seven refusals and no acceptance would be satisfied
	// by a function that refuses everything, which is the other way to be
	// green over nothing.
	p, uid, err := localPrincipal(account, wantName, good, groups)
	if err != nil {
		t.Fatalf("localPrincipal refused a record it should mirror: %v", err)
	}
	if uid != 1000 {
		t.Errorf("uid came back %d, want 1000", uid)
	}
	if p.Authority != ident.AuthorityLocal {
		t.Errorf("authority is %d, want AuthorityLocal", uint8(p.Authority))
	}
	if p.ID != "1000"+ident.PrincipalIDSeparator+"1000" {
		t.Errorf("principal.id is %q, want the POSIX uid:gid form", p.ID)
	}
	if p.GUID != "" {
		t.Errorf("principal.guid is %q; there is no local analogue of an AD objectGUID and "+
			"inventing one would be a self-issued identifier", p.GUID)
	}
	if !reflect.DeepEqual(p.Groups, groups) {
		t.Errorf("groups came back %v, want %v", p.Groups, groups)
	}
}

// ★★ THE ELEVATED-ONLY GATE, WHICH HAD NO WITNESS AT ALL.
//
// The mutation round deleted it and the whole suite stayed green: nothing in a
// Go test suite runs main, so the one check that decides whether this command
// may act had no test of any kind. As a function of one number it has two arms
// and both have a population.
func TestOnlyRootMayIssueAnIdentity(t *testing.T) {
	if err := requireElevated(rootUID); err != nil {
		t.Errorf("requireElevated refused uid %d, which is the one uid that may run this: %v", rootUID, err)
	}
	for _, euid := range []int{1, 500, 1000, os.Geteuid() + 1} {
		err := requireElevated(euid)
		if !errors.Is(err, errNotElevated) {
			t.Errorf("requireElevated(%d) returned %v, want errNotElevated — an install root built "+
				"by an unprivileged process is owned by that process, and a substrate that owns its "+
				"own install record can replace it", euid, err)
		}
	}
}

// ★ THE SCHEMA NUMBER'S INDEPENDENT WITNESS.
//
// The mutation round changed ident.RecordSchema from 2 to 3 and everything
// stayed green — correctly, in a sense: the installer WRITES the constant and
// the loader READS it, so the two agree at any value. That is what deriving
// buys, and it is also what it costs: nothing in the tree held the number to
// the SPECIFICATION, so the one wrong digit would have produced records that
// only this binary can read.
//
// The identity design's install.json, verbatim:
// { … "root": "/opt/driver/alpha", "schema": 2, … }
// A digit is exactly what belongs in a test here, because it is a fact about an
// on-disk format that no code in this module contains.
func TestTheSchemaIsTheNumberTheIdentityDesignStates(t *testing.T) {
	const v3 = 2
	if ident.RecordSchema != v3 {
		t.Errorf("ident.RecordSchema is %d and the identity design's install.json says %d. Every record this "+
			"installer writes carries that number and every daemon holds it to the same constant, "+
			"so the two agree at any value and only the specification can say which one is right",
			ident.RecordSchema, v3)
	}
}

// ★★ THE RECORD AGAINST THE OPERATOR'S INPUTS — the direction that cannot be
// masked, and a mutation-round finding.
//
// TestTheRecordRoundTripsThroughInstallRecord compares what is ON DISK against
// what was PLANNED, which catches an encoding fault and nothing else: a
// mutation inside resolve moves both sides of that comparison at once and it
// stays green. Measured — inventing an adopted_store_head and hardcoding it
// into the record passed the whole suite, because the plan and the file agreed
// about the invention.
//
// This project has met this shape three times before: a test asserts an
// OUTCOME while the property is a PATH to that outcome, and any second path to
// the same outcome makes the assertion blind. The unmaskable direction is
// INPUT against RECORD, because the input is the operator's and the record is
// this command's.
func TestTheRecordCarriesTheOperatorsInputsAndNothingElse(t *testing.T) {
	f := newFixture(t)
	f.in.adoptedHead = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4"
	p := f.install(t)
	r := p.record

	if r.Root != f.root {
		t.Errorf("record.root is %q, the operator gave %q", r.Root, f.root)
	}
	if r.OperatorGroup != f.in.operatorGroup {
		t.Errorf("record.operator_group is %q, the operator gave %q — it is in the ROOT-OWNED file "+
			"precisely so the substrate can neither widen the set nor join it", r.OperatorGroup, f.in.operatorGroup)
	}
	if r.AdoptedHead != f.in.adoptedHead {
		t.Errorf("record.adopted_store_head is %q, the operator gave %q. A store head this command "+
			"chose is a claim about which DAG this install inherits, made by the party that is "+
			"supposed to be recording the operator's answer", r.AdoptedHead, f.in.adoptedHead)
	}
	if !reflect.DeepEqual(r.Origins, f.in.origins) {
		t.Errorf("record.origins is %v, the operator gave %v. It is the CLOSED CORS allow-list, and the UI "+
			"design hands over its extension's origin at packaging time: this command must not invent an entry "+
			"and must not drop one", r.Origins, f.in.origins)
	}
	if !reflect.DeepEqual(r.Profiles, f.in.profiles) {
		t.Errorf("record.profiles is %v, the operator gave %v", r.Profiles, f.in.profiles)
	}
	if r.Principal.Name != f.in.principal {
		t.Errorf("record.principal.name is %q, the operator gave %q", r.Principal.Name, f.in.principal)
	}
}

// ★ THE DISPOSITION OVERRIDE'S BYTES. Another mutation-round finding: writing
// the install record's bytes into identity/prompts/main.md passed the whole
// suite, because every test asserted the file's MODE and none asserted its
// CONTENT. The disposition-override rule is about a disposition the substrate
// cannot replace, and a file with the wrong disposition in it is not a smaller
// version of that.
func TestTheDispositionOverrideIsThePromptTheOperatorGave(t *testing.T) {
	f := newFixture(t)
	f.install(t)

	got, err := os.ReadFile(filepath.Join(ident.IdentityDir(f.root), promptsDirName, promptFileName))
	if err != nil {
		t.Fatalf("reading the installed disposition override: %v", err)
	}
	if !bytes.Equal(got, f.prompt) {
		t.Errorf("identity/prompts/main.md holds %q and -prompt held %q", got, f.prompt)
	}
	// And it is not the record: the two files are written by one loop over one
	// slice of entries, and a swapped body is a real way for that loop to be
	// wrong.
	if bytes.Contains(got, []byte(`"install_id"`)) {
		t.Error("the disposition override contains the install record")
	}
}
