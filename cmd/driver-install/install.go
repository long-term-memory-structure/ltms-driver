package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// ⛔ THE MODES AND OWNERS OF THE SPLIT ROOT: the root, identity/ and what is in
// it root:root and not writable by the substrate; var/ the substrate's.
//
// They are the INSTALLER's knowledge and they live here rather than in
// internal/ident, which requires var/ to EXIST and never asks what mode it has.
// A mode constant in that package would be a fact with a producer, a consumer
// and no reader in the package holding it.
//
// The three constants are three REASONS, not three numbers that happen to
// coincide. Two of them share a value because they share the reason.
const (
	// The IMMUTABLE HALF. root:root, world-readable and world-traversable, and
	// the substrate can neither create nor unlink inside it.
	//
	// ★ THE DIRECTORY MODE IS THE LOAD-BEARING ONE. Under POSIX, unlink and
	// create are governed by write+execute on the DIRECTORY rather than by the
	// entry's own owner and mode — reproduced in the identity design, where a
	// 0444 install.json inside a substrate-owned directory is removed and
	// rewritten with both of an earlier version's stated checks green. That
	// measurement is why every directory here carries a stated owner and mode.
	modeImmutableDir fs.FileMode = 0o755

	// install.json and main.md. World-readable BY DESIGN: install.json is
	// enumerable by an admin, which is also why UUID and AuthorityKind both
	// carry text codecs.
	modeImmutableFile fs.FileMode = 0o644

	// The MUTABLE HALF, and the one mode with a mechanism rather than a
	// convention behind it. 0710 is owner-rwx, group--x, other---: the operator
	// group may TRAVERSE var/, reaching an entry under it by name as far as that
	// entry's own mode allows, and may NOT LIST it or change its entries; anyone
	// else may do neither. An earlier version of the identity design had 0700
	// uspcs:uspcs, which locks the operator's own CLI out of the socket — a
	// defect.
	//
	// ⚠ IT IS THE ONLY WRITABLE DIRECTORY IN THE PLAN, and that is the seam
	// invariant rather than an accident of this list: everything the substrate
	// writes at runtime — store/, workspace/, memory/, transcripts/, lease.json,
	// uspcs.lock, secrets.txt — lands under the one entry carrying this mode.
	// A second writable entry here would be a second place to fence.
	modeMutableDir fs.FileMode = 0o710
)

// rootUID and rootGID are the owner of the immutable half. They are named
// rather than spelled 0 at four call sites, and the euid gate in main compares
// against the same value it will later chown to.
const (
	rootUID = 0
	rootGID = 0
)

// promptsDirName and promptFileName are identity/prompts/main.md's tail.
//
// ⚠ Only the TAIL. The identity/ half comes from ident.IdentityDir, which is
// the shared definition; these two segments are the installer's own, because
// internal/ident has nothing to do with the disposition override and
// internal/config's SystemPromptFile default ("prompts/main.md", in
// config.Default) is a path relative to a FLAT root that this layout replaces.
// The default still is that path: an installed root reaches this location
// because `make install` writes "system_prompt_file":
// "identity/prompts/main.md" into its driver.json.
const (
	promptsDirName = "prompts"
	promptFileName = "main.md"
)

// inputs is the operator's whole surface. Every field is stated; nothing here
// has a default that decides anything.
type inputs struct {
	root          string            // the install root
	account       string            // the OS account the substrate runs as
	principal     string            // the name the record's principal will carry
	operatorGroup string            // the OS group whose members are KindOperator
	issuer        string            // the authority selector: "local" | "ad"
	promptFile    string            // source for identity/prompts/main.md
	origins       []string          // the CLOSED CORS allow-list; may be empty
	profiles      map[string]string // spawn profile -> role; may be empty
	adoptedHead   string            // the dag head this install adopts, or ""
}

// entry is one path the installer creates, with the owner and mode the
// identity design states for it. dir and body are exclusive.
type entry struct {
	path string
	dir  bool
	mode fs.FileMode
	uid  int
	gid  int
	who  string // "root:root", "uspcs:driver-operators" — for messages only
	body []byte
}

// plan is everything the installer decided BEFORE it touched the filesystem.
//
// The split exists so that the decisions can be inspected — by a test, and by
// the verify steps — separately from the acts. The two stages after it are
// unprivileged (create, verifyModes) and privileged (applyOwnership,
// verifyOwnership), and that seam is where the testable half ends.
type plan struct {
	root    string
	record  ident.InstallRecord
	entries []entry
}

// Named refusals. Every one of them is a PATH: nothing below recovers by
// choosing a value the operator did not supply.
var (
	// errMissingInput is a required flag left empty. There is no default for
	// any of them: a default here is the installer deciding an identity.
	errMissingInput = errors.New("driver-install: a required input is missing")

	// errNotElevated is the whole component's premise. An install root built by
	// an unprivileged process is owned by that process, and the substrate that
	// owns its own install record can issue itself — which is the defect the
	// split root exists to remove.
	errNotElevated = errors.New("driver-install: this must run elevated")

	// errAlreadyInstalled is a second issuance over a first. The InstallID is
	// minted "by the elevated installer, once" and "never reused" (the identity
	// design): a re-mint would orphan every artifact the previous InstallID
	// names, so the refusal has no -force. Removing the record is a thing the
	// operator does deliberately, with a shell, and is then answerable for.
	errAlreadyInstalled = errors.New("driver-install: this root already carries an install record")

	// errAccountLookup is the local account database failing to answer about
	// the account or the group the operator named.
	errAccountLookup = errors.New("driver-install: the local account database could not answer")

	// errPrincipalDisagrees is -principal against the account database's
	// answer. Same shape as ident's agreeWithRecord: two copies of one fact,
	// fatal on disagreement, and the message names both sources.
	errPrincipalDisagrees = errors.New("driver-install: -principal disagrees with the account")

	// errNoAuthorityClient is a selector this tree cannot ask. It is a REFUSAL
	// rather than a set of flags for the missing values, because a SID typed on
	// a command line is an identifier the authority is supposed to ISSUE.
	errNoAuthorityClient = errors.New("driver-install: there is no client for that authority here")

	// errEmptyDisposition is a -prompt file with no bytes in it.
	// config.SystemPrompt returns "" and a NIL ERROR for a missing prompt file,
	// so an empty main.md is a silently empty disposition override — the
	// disposition-override rule's subject, failing open.
	errEmptyDisposition = errors.New("driver-install: the disposition override is empty")

	// errModeNotAsSet is the mode that was ASKED FOR against the mode the
	// filesystem actually carries. It is a separate path from a failed chmod
	// because a chmod that returns nil and a mode that is right are two facts.
	errModeNotAsSet = errors.New("driver-install: a path does not carry the mode it was given")

	// errOwnerNotAsSet is the same check for uid and gid.
	errOwnerNotAsSet = errors.New("driver-install: a path does not carry the owner it was given")

	// errBuild is a filesystem operation that failed.
	errBuild = errors.New("driver-install: the install root could not be built")
)

// requireElevated is the whole component's premise, as a FUNCTION OF ONE
// NUMBER rather than a condition inside main.
//
// ⚠ MEASURED, in the mutation run of the change that built the installer: as
// `if os.Geteuid() != rootUID` inside main, deleting the gate stayed GREEN —
// nothing in a Go test suite runs
// main, so the one check that decides whether this command may act at all had
// no witness of any kind. Taking the euid as a parameter gives both arms a
// population and costs one line at the call site.
//
// An install root built by an unprivileged process is owned by that process,
// and a substrate that owns its own install record can replace it — which is
// self-issuance through the back door, with every file-mode check green (the
// identity design's reproduction). There is no -skip-chown and there will not
// be one: a flag that produces a substrate-owned install root is the fence's
// own off switch.
func requireElevated(euid int) error {
	if euid == rootUID {
		return nil
	}
	return fmt.Errorf("%w: this process's effective uid is %d. It issues an identity to an account "+
		"that is not its own and builds a root the substrate cannot write, so it must be able to "+
		"chown to root:root — which is uid %d and nothing else. Nothing has been created",
		errNotElevated, euid, rootUID)
}

// resolve turns the operator's inputs into a plan, or refuses.
//
// ⛔ IT ASKS THE AUTHORITY ABOUT THE ACCOUNT, and the account is NOT this
// process. That is the one place this file's discipline differs from
// ident.Resolve's, and the difference is the reason both are correct:
// ident.Resolve answers "who am I running as" and must therefore never take a
// name from anywhere (a lookup BY NAME answers about whatever name it was
// given, and user.Current() reaches os.Getenv("USER") inside the standard
// library with a nil error whenever cgo is off, which was measured). This
// function answers "who is the substrate", about an account this process is
// deliberately not, so a name is the only possible key and user.Lookup is the
// right call.
//
// Nothing it does touches the filesystem except reading the prompt file and
// checking that no record is already there.
func resolve(in inputs) (*plan, error) {
	for _, req := range []struct{ flag, value string }{
		{"-root", in.root},
		{"-account", in.account},
		{"-principal", in.principal},
		{"-operator-group", in.operatorGroup},
		{"-issuer", in.issuer},
		{"-prompt", in.promptFile},
	} {
		if req.value == "" {
			return nil, fmt.Errorf("%w: %s. Every input to this command is stated by the operator; "+
				"none of them has a default, because a default here is this process choosing part "+
				"of an identity it is supposed to be issuing on someone else's authority",
				errMissingInput, req.flag)
		}
	}
	for _, o := range in.origins {
		if err := checkOrigin(o); err != nil {
			return nil, err
		}
	}

	root, err := filepath.Abs(in.root)
	if err != nil {
		return nil, fmt.Errorf("%w: resolving -root %q to an absolute path: %v", errBuild, in.root, err)
	}

	// ⛔ BEFORE ANYTHING IS MINTED. The identity design: the InstallID is issued
	// once and never reused, so a second run over a live root is refused rather
	// than merged, and it is refused before a UUID is spent.
	recordPath := ident.InstallRecordPath(root)
	if _, err := os.Stat(recordPath); err == nil {
		return nil, fmt.Errorf("%w: %s exists. The InstallID is issued ONCE and never reused, so a "+
			"second run here would orphan every artifact the first one named. There is no -force: "+
			"remove that file deliberately, or install into a different root",
			errAlreadyInstalled, recordPath)
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("%w: stat %s: %v", errBuild, recordPath, err)
	}

	// The selector is decoded through ident's OWN codec rather than compared
	// against strings written here. "local" and "ad" are that package's
	// spellings, the record carries the same value, and Open holds
	// driver.json's identity.issuer to it — three readings of one fact, so this
	// file must not become a fourth place it is spelled.
	var authority ident.AuthorityKind
	if err := authority.UnmarshalText([]byte(in.issuer)); err != nil {
		return nil, fmt.Errorf("driver-install: -issuer %q: %w", in.issuer, err)
	}
	if authority != ident.AuthorityLocal {
		form, _ := authority.MarshalText()
		return nil, fmt.Errorf("%w: -issuer %q. A record on that track carries a principal.id and a "+
			"principal.guid the DIRECTORY issues, and this tree has no client that can ask for them "+
			"(internal/ident's ad issuer is a stub). Accepting them as flags would let an operator "+
			"TYPE an identifier the authority is supposed to issue, which is self-issuance with an "+
			"extra step. This track opens when the AD issuer is built, and it is not built yet",
			errNoAuthorityClient, form)
	}

	principal, uid, err := resolveAccount(in.account, in.principal)
	if err != nil {
		return nil, err
	}

	group, err := user.LookupGroup(in.operatorGroup)
	if err != nil {
		return nil, fmt.Errorf("%w: the group %q named by -operator-group: %v. The installer gives "+
			"var/, the mutable half, to the account and that group with mode %04o: the group's members can "+
			"reach an entry under var/ by name, as far as that entry's own mode allows, and cannot list var/ "+
			"or create, rename or delete anything in it. Under the usual umask 022 the daemon makes "+
			"var/store, var/transcripts, var/memory and var/workspace readable to them, the user's turns "+
			"included; var/secrets.txt, var/lease.json and var/uspcs.lock are the account's alone (0600). "+
			"The install record names it as the operator group; a group that does not exist has no gid "+
			"to give and no members to name",
			errAccountLookup, in.operatorGroup, err, modeMutableDir)
	}
	operatorGID, err := strconv.Atoi(group.Gid)
	if err != nil {
		return nil, fmt.Errorf("%w: the group %q has gid %q, which is not a number this platform's "+
			"chown can take", errAccountLookup, in.operatorGroup, group.Gid)
	}

	disposition, err := os.ReadFile(in.promptFile)
	if err != nil {
		return nil, fmt.Errorf("%w: reading -prompt %s: %w", errBuild, in.promptFile, err)
	}
	if len(disposition) == 0 {
		return nil, fmt.Errorf("%w: -prompt %s is zero bytes. config.SystemPrompt() answers \"\" "+
			"with a NIL ERROR for a prompt it cannot read, so an empty override is indistinguishable "+
			"from no override at every call site — and the rule for the disposition override is that "+
			"the substrate can neither write it NOR REPLACE it, which says nothing about one that was never there",
			errEmptyDisposition, in.promptFile)
	}

	host, err := os.Hostname()
	if err != nil || host == "" {
		return nil, fmt.Errorf("%w: this machine's hostname is unavailable (%v), and issued_by is "+
			"\"installer@<host>\" — the one field that says WHERE the record was issued",
			errBuild, err)
	}

	// ★ THE MINT. This is the one place in the tree entitled to call it, and it
	// is why this command is a separate binary: the substrate cannot issue
	// itself, so the party that issues has to be somewhere the substrate cannot
	// reach. See prohibitions_test.go.
	installID, err := ident.NewUUID()
	if err != nil {
		return nil, fmt.Errorf("%w: minting the InstallID: %v", errBuild, err)
	}

	// ⚠ PRESENT-AND-EMPTY, NEVER ABSENT, and this is not tidiness.
	// InstallRecord.clone's comment (record.go): "An absent list and an
	// empty list are different facts on a file that decides who may talk to
	// this daemon." [] is DENY EVERYTHING; null is "the installer did not
	// speak". It was asked for none, so it says none.
	origins := in.origins
	if origins == nil {
		origins = []string{}
	}
	profiles := in.profiles
	if profiles == nil {
		profiles = map[string]string{}
	}

	record := ident.InstallRecord{
		InstallID:     installID,
		IssuedAt:      time.Now().UTC(),
		IssuedBy:      "installer@" + host,
		Root:          root,
		Schema:        ident.RecordSchema,
		Principal:     principal,
		OperatorGroup: in.operatorGroup,
		AdoptedHead:   in.adoptedHead,
		Profiles:      profiles,
		Origins:       origins,
	}

	// ⛔ MARSHALLED THROUGH THE TYPE Open UNMARSHALS — the Go-command decision.
	// The schema of this file is defined ONCE, by InstallRecord and its json
	// tags; a hand-assembled object here would be a second content-bearing
	// definition of it, and a place the two can disagree the day a field is
	// added. Indented because the file is world-readable so an admin can
	// enumerate installs, and an admin reading it is the reason it carries text
	// forms at all.
	body, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("%w: encoding the install record: %v", errBuild, err)
	}
	body = append(body, '\n')

	identityDir := ident.IdentityDir(root)
	promptsDir := filepath.Join(identityDir, promptsDirName)
	substrateOwner := principal.Name + ":" + in.operatorGroup

	return &plan{
		root:   root,
		record: record,
		// Directories before the files inside them: create walks this in order.
		entries: []entry{
			{path: root, dir: true, mode: modeImmutableDir, uid: rootUID, gid: rootGID, who: "root:root"},
			{path: identityDir, dir: true, mode: modeImmutableDir, uid: rootUID, gid: rootGID, who: "root:root"},
			{path: promptsDir, dir: true, mode: modeImmutableDir, uid: rootUID, gid: rootGID, who: "root:root"},
			{path: recordPath, mode: modeImmutableFile, uid: rootUID, gid: rootGID, who: "root:root", body: body},
			{path: filepath.Join(promptsDir, promptFileName), mode: modeImmutableFile, uid: rootUID, gid: rootGID, who: "root:root", body: disposition},
			{path: ident.MutableDir(root), dir: true, mode: modeMutableDir, uid: uid, gid: operatorGID, who: substrateOwner},
		},
	}, nil
}

// resolveAccount asks the account database about the substrate's account.
//
// ⛔ IT IS THE LOOKUP AND NOTHING ELSE. Every rule that can be decided WITHOUT a
// machine is in localPrincipal below, and the split is not tidiness — it is the
// only way those rules get a population.
//
// ⚠ MEASURED, in the mutation run of the change that built the installer: with
// the decisions inside this function, deleting the empty-group-list refusal
// stayed GREEN
// against the whole suite, because no test can construct an account that has no
// groups — every real account is in at least its primary group, and the only
// accounts this function can be pointed at are real. Three more arms (a nil
// record, a non-decimal uid, a non-decimal gid) had the same zero population
// for the same reason. internal/ident's local issuer had already made this cut
// for the same reason and said so; this is that lesson applied one package
// over, after the mutation found it rather than before.
func resolveAccount(account, wantName string) (ident.Principal, int, error) {
	u, err := user.Lookup(account)
	if err != nil {
		return ident.Principal{}, -1, fmt.Errorf("%w: the account %q named by -account: %v",
			errAccountLookup, account, err)
	}
	groups, err := u.GroupIds()
	if err != nil {
		return ident.Principal{}, -1, fmt.Errorf("%w: reading the group ids of %q: %v",
			errAccountLookup, account, err)
	}
	return localPrincipal(account, wantName, u, groups)
}

// localPrincipal turns ONE account-database record into the Principal the
// install record carries, or refuses. PURE — every arm below has a population
// that does not depend on which machine the test runs on.
//
// It returns the uid alongside the Principal because chown needs a number and
// Principal.ID is text: one lookup, two shapes, no second source. The GID it
// parses is DISCARDED on purpose — var/ is chowned to the account's uid and the
// OPERATOR GROUP's gid, never to the account's own primary group, which is what
// makes 0710 the operator fence rather than a private directory. The parse is
// kept because Principal.ID carries that gid as text and ident's canonicalID
// rejects a non-decimal one at Verify time, where the refusal would arrive as a
// verdict about the account instead of as a fault in this record.
func localPrincipal(account, wantName string, u *user.User, groups []string) (ident.Principal, int, error) {
	if u == nil {
		return ident.Principal{}, -1, fmt.Errorf("%w: the account database returned neither a "+
			"record nor an error for %q", errAccountLookup, account)
	}

	// ⛔ TWO COPIES OF ONE FACT, AND A DISAGREEMENT IS FATAL. Open's
	// agreeWithResolved (open.go) compares the record's principal.name
	// against what the LIVE authority resolves the running process to, so a
	// record whose name is not this account's username is a root that cannot be
	// started — discovered at first boot instead of here. The message names
	// both sources, for the same reason ident's does: a reader must not have to
	// guess which of the two to change.
	if u.Username != wantName {
		return ident.Principal{}, -1, fmt.Errorf(
			"%w: -principal is %q and the account database says the account %q is called %q. "+
				"ident.Open compares the record's principal.name against the live authority's "+
				"answer and refuses to start on a mismatch, so this install would be dead at first "+
				"boot", errPrincipalDisagrees, wantName, account, u.Username)
	}

	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return ident.Principal{}, -1, fmt.Errorf("%w: the account %q has uid %q, which is not a "+
			"number this platform's chown can take. This installer builds the POSIX split root; a "+
			"SID belongs to the AD track, which is not built yet", errAccountLookup, account, u.Uid)
	}
	if _, err := strconv.Atoi(u.Gid); err != nil {
		return ident.Principal{}, -1, fmt.Errorf("%w: the account %q has gid %q, which is not a "+
			"number this platform's chown can take", errAccountLookup, account, u.Gid)
	}

	// ⚠ AN EMPTY GROUP LIST IS A REFUSAL AND NOT AN EMPTY PRINCIPAL — the same
	// rule ident's localPrincipal states, for the same reason: internal/perm
	// reads Groups to decide who is an operator, so a record carrying none
	// would be a policy claim built out of an instrument that returned nothing.
	// Every account is in at least its primary group.
	if len(groups) == 0 {
		return ident.Principal{}, -1, fmt.Errorf("%w: the account database returned no group "+
			"ids at all for %q. Every account is in at least its primary group, so a list of length "+
			"zero is an instrument that did not measure", errAccountLookup, account)
	}

	return ident.Principal{
		Authority: ident.AuthorityLocal,
		Name:      u.Username,
		ID:        u.Uid + ident.PrincipalIDSeparator + u.Gid,
		// GUID is EMPTY on the local track. There is no local analogue of an AD
		// objectGUID and inventing one would be a self-issued identifier inside
		// the struct whose whole value is that this process did not author it.
		GUID:   "",
		Groups: groups,
	}, uid, nil
}

// create builds the tree and sets every mode. UNPRIVILEGED — this is the half a
// test can run.
//
// ⚠⚠ THE MODE ARGUMENT TO MkdirAll AND WriteFile IS A REQUEST, NOT A RESULT.
// Both pass it through the process umask, so under the common 0022 a 0710
// request lands as 0710 and under 0027 it lands as 0710 as well — but under
// 0077 it lands as 0700, and a 0644 request lands as 0600. The ident.Open
// change shipped two negative test arms that were green over a population of
// ZERO for exactly this: its 0600 fixtures were really 0644. Neither does
// MkdirAll touch the mode of a directory that already exists.
//
// ⟹ every mode is set with os.Chmod AFTER creation, which takes no umask, and
// verifyModes then reads back what the filesystem actually carries.
func create(p *plan) error {
	for _, e := range p.entries {
		if e.dir {
			if err := os.MkdirAll(e.path, e.mode); err != nil {
				return fmt.Errorf("%w: creating the directory %s: %w", errBuild, e.path, err)
			}
		} else {
			if err := os.WriteFile(e.path, e.body, e.mode); err != nil {
				return fmt.Errorf("%w: writing %s: %w", errBuild, e.path, err)
			}
		}
		if err := os.Chmod(e.path, e.mode); err != nil {
			return fmt.Errorf("%w: setting mode %#o on %s: %w", errBuild, e.mode, e.path, err)
		}
	}
	return nil
}

// verifyModes reads back the mode of every path. UNPRIVILEGED.
//
// It exists because a chmod that returned nil and a path that carries the right
// mode are two different facts, and the one worth reporting is the second. This
// is the unprivileged half of the identity design's stated verification (its
// live check, `stat -c '%n %U %a'`).
func verifyModes(p *plan) error {
	for _, e := range p.entries {
		fi, err := os.Stat(e.path)
		if err != nil {
			return fmt.Errorf("%w: %s: %v", errModeNotAsSet, e.path, err)
		}
		if fi.IsDir() != e.dir {
			return fmt.Errorf("%w: %s is a directory=%v and the layout says directory=%v",
				errModeNotAsSet, e.path, fi.IsDir(), e.dir)
		}
		if got := fi.Mode().Perm(); got != e.mode {
			return fmt.Errorf("%w: %s carries %#o and the layout says %#o",
				errModeNotAsSet, e.path, got, e.mode)
		}
	}
	return nil
}

// applyOwnership is the ONE PRIVILEGED STAGE, and it is not tested here.
//
// ⛔ chown to 0:0 is EPERM for every process that is not root, so there is no
// way to exercise this as an ordinary user and no way to fake it that is not a
// lie. What IS tested unprivileged is the refusal: TestOwnershipIsTheStageThatNeedsRoot
// runs it as the test user and asserts it fails with a permission error, so the
// PATH is executed and the arm that cannot run here is the success, not the
// code.
//
// The stage that covers the success is the LIVE one: the identity design's
// live check, `stat -c '%n %U %a' <root> <root>/identity
// <root>/identity/install.json <root>/identity/prompts` → root 755, root 755,
// root 644, root 755, which the operator runs against a real install root and
// which verifyOwnership below re-runs from inside the installer at the end of
// every real install.
func applyOwnership(p *plan) error {
	for _, e := range p.entries {
		if err := os.Chown(e.path, e.uid, e.gid); err != nil {
			// TWO %w VERBS. The class (errBuild) is what this command's own
			// callers branch on, and the SYSCALL's error is what says whether
			// this run simply lacked privilege — errors.Is(err, fs.ErrPermission)
			// is the difference between "run it under sudo" and "something else
			// is wrong with this root", and a %v here would collapse both into
			// text. This project has met exactly this once already: two %v
			// where %w belonged, collapsing two distinct sentinels into
			// untestable strings.
			return fmt.Errorf("%w: chown %s to %s (%d:%d): %w",
				errBuild, e.path, e.who, e.uid, e.gid, err)
		}
	}
	return nil
}

// verifyOwnership reads back the uid and gid of every path. Same stage as
// applyOwnership: it is the installer's own instrument on the live machine, and
// it is what makes the success arm observable somewhere.
func verifyOwnership(p *plan) error {
	for _, e := range p.entries {
		fi, err := os.Stat(e.path)
		if err != nil {
			return fmt.Errorf("%w: %s: %v", errOwnerNotAsSet, e.path, err)
		}
		uid, gid, err := statOwner(fi)
		if err != nil {
			return fmt.Errorf("%w: %s: %v", errOwnerNotAsSet, e.path, err)
		}
		if uid != e.uid || gid != e.gid {
			return fmt.Errorf("%w: %s is owned by %d:%d and the layout says %s (%d:%d)",
				errOwnerNotAsSet, e.path, uid, gid, e.who, e.uid, e.gid)
		}
	}
	return nil
}

// report renders what was built, in the shape of the identity design's stated
// verification so the two can be compared by eye.
func report(w io.Writer, p *plan) {
	fmt.Fprintf(w, "issued %s\n", p.record.InstallID)
	fmt.Fprintf(w, "  principal   %s  %s  (authority %s)\n",
		p.record.Principal.Name, p.record.Principal.ID, mustText(p.record.Principal.Authority))
	fmt.Fprintf(w, "  group       %s\n", p.record.OperatorGroup)
	fmt.Fprintf(w, "  issued_by   %s\n", p.record.IssuedBy)
	fmt.Fprintf(w, "  origins     %d · profiles %d\n", len(p.record.Origins), len(p.record.Profiles))
	fmt.Fprintln(w)
	for _, e := range p.entries {
		fmt.Fprintf(w, "  %-8s %-5o %s\n", e.who, e.mode, e.path)
	}
}

// mustText renders an AuthorityKind for the report. The error cannot be reached
// from here — resolve refuses anything that is not AuthorityLocal — so it is
// rendered rather than returned, and rendered as the failure it would be.
func mustText(a ident.AuthorityKind) string {
	b, err := a.MarshalText()
	if err != nil {
		return fmt.Sprintf("<unwritable: %v>", err)
	}
	return string(b)
}
