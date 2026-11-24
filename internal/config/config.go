// Package config loads driver settings and provider credentials.
package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

type Thresholds struct {
	// Fractions of the window at which the lifecycle hooks fire.
	Notice  float64 `json:"notice"`  // start telling the agent where it stands
	Warn    float64 `json:"warn"`    // tell it to converge and write state to disk
	Handoff float64 `json:"handoff"` // stop the window and hand off
}

// Duration is a time.Duration that crosses driver.json AS A STRING — "12h",
// "45m" — because JSON has no duration and the two plausible number forms are
// indistinguishable on the page.
//
// ⚠ THE STRING FORM IS THE POINT, not the convenience. A bare `"lease_ttl": 12`
// unmarshalled into a time.Duration is TWELVE NANOSECONDS: it parses, it is not
// zero, and it produces a lease that expired before Open returned. Rejecting
// the number outright is what keeps that from being a value nobody typed on
// purpose and every later check passes over.
type Duration time.Duration

func (d Duration) String() string { return time.Duration(d).String() }

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("a duration is written as a STRING here — \"12h\", \"45m\" — and %s is not "+
			"one: a bare number would be read as NANOSECONDS", string(b))
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("%q is not a duration: %v", s, err)
	}
	*d = Duration(v)
	return nil
}

// Identity is driver.json's `identity` block: what the SUBSTRATE-SIDE
// configuration CLAIMS about this install. The three field names are taken
// from ident.Expectation's own field comments, which name the driver.json key
// each one is read from, and this struct exists so that the file the operator
// can write is parsed in exactly one place.
//
// ⛔ IT IS PARSED HERE AND DECIDED NOWHERE HERE. Not one of these fields is
// validated in this package, deliberately: ident.Expectation.validate() already
// refuses each of them by name — an empty principal_name, an empty issuer, a
// non-positive lease_ttl — and it refuses them against the ROOT-OWNED record,
// which this package cannot see. A second validator here would be a second
// mechanism producing the same refusal, and a test could not tell which of the
// two fired. There is one decider and it is ident.Open.
//
// ★★ AND THE lease_ttl DEFAULT BELOW DOES NOT MAKE THIS A SECOND DECIDER —
// which is the question a default applied BEFORE validation has to answer,
// because it changes what a zero arriving at the validator MEANS.
//
//	Default() decides WHAT "NOBODY SAID" MEANS. That is a question about an
//	ABSENT key, and it can only be asked here: Load fills the defaults and then
//	unmarshals driver.json over them, so this package is the only place that
//	can still tell an absent key from a present one. By the time ident sees an
//	Expectation, both look like a time.Duration.
//
//	ident.Expectation.validate() decides WHETHER WHAT WAS SAID IS USABLE. That
//	is a question about a PRESENT value, held against the ROOT-OWNED record,
//	which this package cannot see.
//
// The default SHARPENS the validator rather than shadowing it. `"lease_ttl":
// "0s"` overwrites the default like any other value, so a non-positive TTL
// still reaches validate() and is still refused THERE — and a zero arriving
// there now means an EXPLICIT zero rather than an omitted key. The refusal
// keeps exactly one producer; what changed is that it no longer fires at an
// operator who simply had no opinion about a tolerance.
//
// ⛔⛔ AND THE THREE FIELDS DO NOT TAKE ONE RULE ABOUT DEFAULTS. They split
// IDENTITY from POLICY, and the split is the whole reason Default() below fills
// exactly one of them.
//
//	principal_name and issuer are IDENTITY, and they have NO DEFAULT, ever.
//	A default principal_name is this process choosing part of an identity it is
//	forbidden to issue; a default issuer is an authority nobody named. For these
//	two the zero value means "NOBODY SAID", and ident is where "nobody said" is
//	turned into a fatal start error. There is no value this package could put
//	there that would not be this process naming itself.
//
//	lease_ttl is POLICY — a TOLERANCE, not a name. It says how long a verdict
//	the authority already gave may stand before the authority is asked again.
//	Defaulting it ISSUES NOTHING: the authority is still the only party that
//	ever produces a verdict, and the TTL only bounds how long one is believed.
//	An operator who wants a different tolerance writes one and it wins.
//
// ★ SO DO NOT "RESTORE CONSISTENCY" BY GIVING THE OTHER TWO DEFAULTS. The
// inconsistency is the point, and it is the difference between a number this
// process may choose and a name it may not. The test that a candidate default
// has to pass is not "is one field defaulted or three" — it is: DOES THE
// DEFAULT MAKE THIS PROCESS THE SOURCE OF SOMETHING IT IS SUPPOSED TO BE
// ISSUED? For a tolerance the answer is no; for a principal or an authority it
// is yes, and no amount of symmetry changes that.
type Identity struct {
	PrincipalName string   `json:"principal_name"` // held to identity/install.json's principal.name — NO DEFAULT
	Issuer        string   `json:"issuer"`         // "local" | "ad"; held to the record's principal.authority — NO DEFAULT
	LeaseTTL      Duration `json:"lease_ttl"`      // how long a verdict stands before the authority is asked again; defaults to defaultLeaseTTL
}

// defaultLeaseTTL is what identity.lease_ttl means when driver.json does not
// name one. It is spelled in ONE place, and this is it.
//
// ★ WHY AN HOUR, so a successor can move it on the same reasoning rather than
// on taste. The refresh fires at WINDOW BOUNDARIES, not on a timer, so this TTL
// bounds exactly one thing: HOW LONG A REVOKED OR UNREACHABLE AUTHORITY GOES
// UNNOTICED. The usual counter-pressure — "a short TTL costs traffic" — is weak
// here: a reachable authority re-verifies at every boundary anyway, and an idle
// daemon simply re-verifies when it next wakes. So the two failure modes are
// not symmetric. TOO SHORT costs a re-ask. TOO LONG means an account revoked at
// 09:00 keeps a shell-holding daemon running until the TTL runs out.
//
// ⚠ IT IS CAPTURED AT ident.Open AND A RESTART IS HOW IT CHANGES. There
// is no live reader, deliberately: a tolerance that can be widened under a
// running process is a tolerance the running process can widen.
const defaultLeaseTTL = Duration(time.Hour)

type Config struct {
	Listen    string `json:"listen"`
	Root      string `json:"-"` // directory holding driver.json; not serialized
	StoreDir  string `json:"store_dir"`
	Workspace string `json:"workspace"` // sandbox root for the file tools

	Model          string `json:"model"`           // provider:wire_id
	WindowOverride int    `json:"window_override"` // 0 = use the catalog window
	MaxOutput      int    `json:"max_output"`      // per-response cap sent to the provider

	Thresholds         Thresholds `json:"thresholds"`
	MaxToolSteps       int        `json:"max_tool_steps"`        // per iteration
	ToolResultCapBytes int        `json:"tool_result_cap_bytes"` // truncate, store full by hash
	HandoffMaxTokens   int        `json:"handoff_max_tokens"`    // ceiling on the handoff document
	SubagentModel      string     `json:"subagent_model"`        // "" = same as main
	SubagentWindow     int        `json:"subagent_window"`
	SubagentMaxSteps   int        `json:"subagent_max_steps"`

	SystemPromptFile string `json:"system_prompt_file"`

	// Economics: what a seat costs, so the API ledger has something to compare to.
	SubscriptionUSDPerMonth   float64 `json:"subscription_usd_per_month"`
	SubscriptionHoursPerMonth float64 `json:"subscription_hours_per_month"`

	GitAutoCommit bool `json:"git_auto_commit"` // commit the store at session end

	SecretsFile string            `json:"secrets_file"`
	Secrets     map[string]string `json:"-"` // provider -> key, never serialized

	// storeDirAsGiven and workspaceAsGiven are store_dir and workspace as driver.json gives them, before Load makes
	// them absolute, so a refusal can echo what the operator wrote.
	storeDirAsGiven, workspaceAsGiven string

	// Identity is the one block in this file the substrate does not get the
	// last word on: ident.Open holds every field of it to root-owned
	// identity/install.json and the record wins. See Identity above.
	Identity Identity `json:"identity"`
}

func Default(root string) *Config {
	return &Config{
		Listen: "127.0.0.1:8178",
		Root:   root,
		// ⛔⛔ THE DEFAULTS ARE MutableDir-RELATIVE, AND THE PREVIOUS ONES
		// DESCRIBED A TREE THE SUBSTRATE CANNOT BUILD. <root>/store and
		// <root>/workspace sit at the TOP of the install root, which is
		// root:root 0755 by cmd/driver-install's design ("the substrate can
		// neither create nor unlink inside it"), so a daemon booted on those
		// defaults dies at dag.Open. The only reason the system ran is that the
		// Makefile's driver.json overrode both — a shipped default nobody can
		// boot, kept alive by a fallback that happens to be present.
		//
		// ⚠ AND THE NAME IS IMPORTED, NOT SPELLED. ident.MutableDir is the one
		// place the mutable half's on-disk name is written down. A
		// filepath.Join(root, "var", …) here would be a second content-bearing
		// copy of that name in a package with a different owner, and the two
		// could disagree the day the directory is renamed again — which is
		// exactly the failure the run/ → var/ rename was itself made to fix.
		StoreDir:                  filepath.Join(ident.MutableDir(root), "store"),
		Workspace:                 filepath.Join(ident.MutableDir(root), "workspace"),
		Model:                     "deepseek:deepseek-chat",
		WindowOverride:            24000,
		MaxOutput:                 1500,
		Thresholds:                Thresholds{Notice: 0.55, Warn: 0.75, Handoff: 0.88},
		MaxToolSteps:              8,
		ToolResultCapBytes:        6000,
		HandoffMaxTokens:          1200,
		SubagentModel:             "",
		SubagentWindow:            12000,
		SubagentMaxSteps:          6,
		SystemPromptFile:          "prompts/main.md",
		SubscriptionUSDPerMonth:   200,
		SubscriptionHoursPerMonth: 40,
		GitAutoCommit:             true,
		SecretsFile:               "secrets.txt",

		// ⛔ ONE FIELD OF Identity IS DEFAULTED AND TWO ARE NOT, and the split
		// is IDENTITY vs POLICY rather than an oversight — see the Identity
		// type's comment, which carries the whole argument.
		//
		// PrincipalName and Issuer are left at their zero on purpose: their
		// zero MEANS "nobody said", and ident.Open turns that into a fatal
		// start error. A defaulted identity would cost the thing the identity
		// is for.
		//
		// LeaseTTL is a tolerance, so its zero is not information — it is just
		// a number nobody chose, and it happens to be the one number that mints
		// a lease which has already expired.
		Identity: Identity{LeaseTTL: defaultLeaseTTL},
	}
}

// Load reads driver.json from root, filling anything absent with defaults, then
// loads credentials. A missing driver.json is not an error: defaults are a
// working configuration. A driver.json its group or other users can write is
// refused (readConfigFile).
func Load(root string) (*Config, error) {
	cfg := Default(root)
	path := filepath.Join(root, "driver.json")
	if b, err := readConfigFile(path, root); err == nil {
		if err := json.Unmarshal(b, cfg); err != nil {
			return nil, fmt.Errorf("driver.json: %w", err)
		}
		cfg.Root = root
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	cfg.storeDirAsGiven, cfg.workspaceAsGiven = cfg.StoreDir, cfg.Workspace
	cfg.StoreDir = cfg.abs(cfg.StoreDir)
	cfg.Workspace = cfg.abs(cfg.Workspace)

	// The two files driver.json names for the daemon to READ are held to the
	// install root before either is read: the secrets file here, the system
	// prompt here and again at every read (SystemPrompt). See confine.
	secretsPath, err := cfg.confinedSecretsPath()
	if err != nil {
		return nil, err
	}
	if cfg.SystemPromptFile != "" {
		if _, err := cfg.confinedPromptPath(); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	secrets, err := LoadSecrets(secretsPath)
	if err != nil {
		return nil, err
	}
	cfg.Secrets = secrets
	return cfg, nil
}

// readConfigFile reads driver.json after checking, on the open file, that neither its group nor other users can
// write it. A file that does not exist returns the open's own error, so os.IsNotExist still answers.
//
// ⛔ driver.json DECIDES WHAT THE DAEMON READS, WHERE IT LISTENS AND WHERE THE AGENT'S FILE TOOLS REACH, so only its
// owner (root, on a root make install built) may change it. make install writes it root:<operator group> 0644; a root
// an earlier build installed keeps the 0664 that build wrote, and a member of the operator group rewrote it there
// (measured: workspace set to "var", after which another local user had the agent read the secrets file). The mode is
// read from the file that was opened, then its bytes from the same descriptor, as for the secrets file.
func readConfigFile(path, root string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if perm := fi.Mode().Perm(); perm&0o022 != 0 {
		return nil, fmt.Errorf("driver.json %s has mode %04o: its group or other users can write it, and it decides "+
			"which files the daemon reads, where it listens and where the agent's file tools reach. driverd refuses a "+
			"driver.json anyone but its owner can change, as it refuses a secrets file others can open.\n"+
			"  next: sudo chmod 644 %s, then start driverd -root %s again", path, uint32(perm), path, root)
	}
	return io.ReadAll(f)
}

func (c *Config) abs(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(c.Root, p)
}

// ⛔⛔ Save() IS DELETED, AND ITS ABSENCE IS THE FIX. It wrote
// filepath.Join(c.Root, "driver.json") at mode 0600 — the TOP of the install
// root, which is root:root 0755, so it could not succeed on any root
// cmd/driver-install built; and if it ever did succeed it would take the
// operator's root:<operator-group> 0644 file and make it substrate-owned 0600.
//
// ★ IT WAS NOT RE-BASED, AND THAT IS THE DECISION RATHER THAN THE EASIER HALF
// OF IT. driver.json is the OPERATOR'S file — the second party at the seam,
// deliberately owned by somebody the substrate is not — and Load reads it at
// filepath.Join(root, "driver.json") and nowhere else. Re-basing the write into
// the mutable half would have produced a file the substrate writes and NOTHING
// READS: the same trap one directory over, wearing the invariant's own name.
// Deleting the writer is the only option that leaves the file with one author.
//
// Its sole caller was internal/config's own TestTheDefaultSurvivesSaveAndLoad,
// which asserted the Duration codec's round trip through driver.json. That test
// keeps both of its arms and marshals the bytes itself — see config_test.go.

// CheckListen refuses a listen address that is not a loopback address, and returns the address the daemon is to
// listen on. A host that is an IP address must be in 127.0.0.0/8 or be ::1, and addr itself is returned. The one name
// accepted is localhost (in any ASCII case: see EqualFoldASCII), and it is resolved: every address it resolves to must be a loopback address,
// and the first IPv4 address among them (else the first address) is returned with the port, as net.Listen would have
// picked it. The daemon listens on that address and not on the name, so the name is not resolved a second time. Every
// other host is refused before anything is resolved. Once the host has passed, the port must be a decimal number
// from 1 to 65535, checked before localhost is resolved (checkListenPort): an empty port or 0 would have net.Listen
// bind a port the system picked. Then brackets may hold only an IPv6 address, also checked before localhost is
// resolved (checkListenBrackets): the API's guard refuses a Host that puts them around anything else. seat names
// where the value came from ("driver.json listen", "the -listen flag") and next is the command that fixes it; both
// go into the refusal as given.
//
// ⛔ THE API HAS NO AUTHENTICATION, so the address it listens on is the whole of
// its fence. Any program that can reach the address reads every turn, reply and
// node, the system prompt, the metrics and the cost, and can drive the agent on
// the account's provider credit (measured as a local user in no group of the
// install). On a loopback address that is every local user; on any other
// address it would be every host that can route to it. The daemon judges the
// address it will actually listen on, so its caller passes the value after any
// flag has overridden driver.json's.
//
// ⚠ A NAME IS NOT AN ADDRESS UNTIL IT IS RESOLVED. This check used to accept the
// name localhost as it stood, and net.Listen bound whatever the resolver gave:
// with /etc/hosts mapping localhost to 0.0.0.0 (root's file), the daemon
// listened on [::]:8178, every address (measured in a container).
//
// ⛔ AND NO NAME BUT LOCALHOST, WHATEVER IT RESOLVES TO. The API's guard
// (internal/server, hostIsOurs and ownOrigin) accepts a request whose Host is the
// listen address's host, and "http://" + that Host as the daemon's own origin.
// This check once accepted any name every address of which was loopback at
// start, and then, with listen = r6d-public.example:8178 and /etc/hosts mapping
// that name to 127.0.0.1 (a container standing in for DNS), requests carrying
// that Host and Origin, as a page served from that name sends once DNS rebinding
// points it at this machine, read the transcript and sent a turn to the provider
// (measured). The owner of a name decides what it resolves to, and when, so the
// resolver cannot judge it: any host that is neither an IP address nor localhost
// is refused before it is resolved. The guard's own list (an IP address,
// localhost) then holds every host it accepts.
func CheckListen(seat, addr, next string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	why := "is not a loopback address"
	switch {
	case err != nil:
		why = fmt.Sprintf("is not a host:port address (%v)", err)
	case host == "":
		why = "has no host, and an empty host listens on every address"
	default:
		if ip := net.ParseIP(host); ip != nil {
			if ip.IsLoopback() {
				if err := checkListenPort(seat, addr, port, next); err != nil {
					return "", err
				}
				if err := checkListenBrackets(seat, addr, host, port, next); err != nil {
					return "", err
				}
				return addr, nil
			}
			break
		}
		if !EqualFoldASCII(host, "localhost") {
			why = fmt.Sprintf("has the host %q: the listen host must be an IP literal with no zone, such as 127.0.0.1 "+
				"or ::1, or localhost. The API's guard takes a request that names the listen host as one that names "+
				"this daemon, and a page at that host as its own origin, so with any other name there a web page served "+
				"from that name could pass the guard once the name resolved to this machine (DNS rebinding)", host)
			break
		}
		if err := checkListenPort(seat, addr, port, next); err != nil {
			return "", err
		}
		if err := checkListenBrackets(seat, addr, host, port, next); err != nil {
			return "", err
		}
		ctx, cancel := context.WithTimeout(context.Background(), listenLookupTimeout)
		ips, lerr := lookupListenHost(ctx, host)
		cancel()
		switch {
		case lerr != nil:
			why = fmt.Sprintf("names a host that did not resolve (%v)", lerr)
		case len(ips) == 0:
			why = "names a host that resolved to no address"
		default:
			var all, bad []string
			for _, a := range ips {
				all = append(all, a.String())
				if !a.IP.IsLoopback() {
					bad = append(bad, a.String())
				}
			}
			if len(bad) == 0 {
				pick := ips[0]
				for _, a := range ips {
					if a.IP.To4() != nil {
						pick = a
						break
					}
				}
				return net.JoinHostPort(pick.String(), port), nil
			}
			why = fmt.Sprintf("names a host that resolves to %s, and %s is not a loopback address",
				strings.Join(all, ", "), strings.Join(bad, ", "))
		}
	}
	return "", fmt.Errorf("%s = %q %s. The HTTP API has no authentication: any program that can reach this "+
		"address can read every turn and drive the agent, so driverd listens only on a loopback address "+
		"(127.0.0.0/8 or ::1, or localhost when every address it resolves to is one of those).\n  next: %s",
		seat, addr, why, next)
}

// checkListenPort refuses a listen port that is not a decimal number from 1 to 65535, in ASCII digits alone (a
// leading zero is allowed). net.Listen takes an empty port, or 0, as any free port and binds one the system picks,
// and it looks a name such as http up as a service: localhost: and 127.0.0.1:0 were accepted, and net.Listen bound
// a port nobody chose (measured with a stand-in resolver on an earlier version of the tree, not by starting the
// daemon). It is called once the host has passed, and before localhost is resolved.
func checkListenPort(seat, addr, port, next string) error {
	if n, err := strconv.ParseUint(port, 10, 16); err == nil && n != 0 {
		return nil
	}
	what := fmt.Sprintf("has the port %q", port)
	if port == "" {
		what = "has an empty port"
	}
	return fmt.Errorf("%s = %q %s: the port must be a decimal number from 1 to 65535, such as 8178. With an empty "+
		"port or port 0 the system picks a free port, and the daemon would listen on a port nobody chose; a name "+
		"such as http would be looked up as a service.\n  next: %s", seat, addr, what, next)
}

// checkListenBrackets refuses a listen address that puts brackets around a host that is not an IPv6 address, which
// leaves an IPv4 address and localhost: net.SplitHostPort takes the brackets off any host before a port, whatever they
// hold, so [127.0.0.1]:8178 passed as 127.0.0.1:8178 does and was returned as given, to listen on, and
// [localhost]:8178 was resolved as localhost (measured on an earlier version of the tree, the check alone), while the
// API's guard (internal/server, hostIsOurs) refuses a Host that puts brackets around anything but an IPv6 address.
// It is called once the host and the port have passed and before localhost is resolved, so a host that holds a ':'
// has passed as an IPv6 address, and the address the refusal names to write instead is the same host and port
// without the brackets.
func checkListenBrackets(seat, addr, host, port, next string) error {
	if !strings.HasPrefix(addr, "[") || strings.Contains(host, ":") {
		return nil
	}
	return fmt.Errorf("%s = %q has the host %q in brackets: brackets go only around an IPv6 address, such as "+
		"[::1]:8178, and the API's guard refuses a request whose Host puts them around anything else; write %s "+
		"instead.\n  next: %s", seat, addr, host, net.JoinHostPort(host, port), next)
}

// EqualFoldASCII reports whether a and b are equal when the ASCII letters A-Z are taken as a-z, and every other byte
// must be the same byte. A host name is compared this way, here and in the server's guard: strings.EqualFold applies
// Unicode simple case folding, under which U+017F LATIN SMALL LETTER LONG S equals "s", so localhost spelled with it
// was taken as localhost, resolved, and accepted (measured on an earlier version of the tree).
func EqualFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// lookupListenHost resolves the listen host localhost, through /etc/hosts and DNS. A test stands in for it.
var lookupListenHost = func(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

// listenLookupTimeout bounds the resolution of a listen host at start.
const listenLookupTimeout = 10 * time.Second

// SystemPrompt returns the main agent's system prompt, or "" if none is set
// or the file does not exist.
//
// ⛔ THE FILE IS HELD TO THE INSTALL ROOT AT EVERY READ, not only at start,
// because the daemon reads it again each time a window opens and a symlink on
// its path can be changed in between. Each read resolves system_prompt_file
// with every symlink evaluated and refuses it outside the install root, inside
// var/, or as the secrets file (confinedPromptPath); then it opens that path
// through the install root's directory handle (os.Root), so a path changed
// after the check cannot take the read outside the root; and it compares the
// file it opened with the secrets file. What remains: a change made between the
// check and the read could still point the read at another file inside var/.
// On a root the installer built, every directory outside var/ is root's, so
// only root can make that change.
func (c *Config) SystemPrompt() (string, error) {
	if c.SystemPromptFile == "" {
		return "", nil
	}
	p, err := c.confinedPromptPath()
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	rootReal, err := filepath.EvalSymlinks(c.Root)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rootReal, p)
	if err != nil {
		return "", err
	}
	r, err := os.OpenRoot(rootReal)
	if err != nil {
		return "", err
	}
	defer r.Close()
	f, err := r.Open(rel)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && c.isSecretsFile(fi) {
		return "", c.promptRefusal(p, c.isTheSecretsFile())
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// CheckStoreAndWorkspace refuses a store_dir or a workspace that is var/ itself, or that holds the secrets file, the
// lease (var/lease.json) or the claim file (var/uspcs.lock), every path with its symlinks evaluated (a path that does
// not exist yet, through its deepest existing directory). The daemon calls it at start, after it holds its claim.
//
// ⛔ THE AGENT'S FILE TOOLS REACH EVERYTHING IN THE WORKSPACE, and every local user can drive the agent through the
// API. Measured before this check: workspace set to "var" started the daemon, and a user in no group of the install
// had the agent read_file var/secrets.txt, var/lease.json and var/uspcs.lock; their content reached that user's
// GET /api/log and GET /api/transcript, and the provider. The store is not reached by read_file, but var/ itself and a
// directory holding those files are refused for store_dir too: it is where the daemon writes what the API serves.
func (c *Config) CheckStoreAndWorkspace() error {
	rootReal, err := filepath.EvalSymlinks(c.Root)
	if err != nil {
		return err
	}
	mutable := resolveExisting(ident.MutableDir(rootReal))
	secrets := ""
	if c.SecretsFile != "" {
		secrets = resolveExisting(c.abs(c.SecretsFile))
	}
	kept := []struct{ what, path string }{
		{fmt.Sprintf("the secrets file (secrets_file = %q)", c.SecretsFile), secrets},
		{"the lease", resolveExisting(ident.LeasePath(rootReal))},
		{"the claim file", resolveExisting(ident.ClaimPath(rootReal))},
	}
	path := filepath.Join(c.Root, "driver.json")
	for _, d := range []struct{ key, given, dir, fix string }{
		{"store_dir", c.storeDirAsGiven, c.StoreDir, "var/store"},
		{"workspace", c.workspaceAsGiven, c.Workspace, "var/workspace"},
	} {
		if d.dir == "" {
			continue
		}
		real := resolveExisting(d.dir)
		var why []string
		if real == mutable {
			why = append(why, "is var/ itself")
		}
		for _, k := range kept {
			if k.path != "" && insideDir(real, k.path) {
				why = append(why, "holds "+k.what+" "+k.path)
			}
		}
		if len(why) == 0 {
			continue
		}
		given := d.given
		if given == "" {
			given = d.dir
		}
		return &ConfinementError{Key: d.key, Value: given, Resolved: real,
			Why: strings.Join(why, ", and ") + ". The agent's file tools reach everything in the workspace and every " +
				"local user can drive the agent through the API, and the store is what the API serves: neither may hold " +
				"the files var/ keeps for the daemon alone.",
			Next: fmt.Sprintf("set %q to %q (sudoedit %s), then start driverd -root %s again", d.key, d.fix, path, c.Root)}
	}
	return nil
}

// resolveExisting evaluates every symlink in p, or, when p does not exist yet, in its deepest existing ancestor, with
// the rest of p joined on: where p is, or would be created.
func resolveExisting(p string) string {
	p = filepath.Clean(p)
	probe := p
	for {
		if real, err := filepath.EvalSymlinks(probe); err == nil {
			rest, err := filepath.Rel(probe, p)
			if err != nil {
				return p
			}
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return p
		}
		probe = parent
	}
}

// ConfinementError is a file driver.json names that the daemon refuses to read:
// the secrets file or the system prompt outside the install root, or the system
// prompt inside var/ or the secrets file itself. It names the key, its value as
// driver.json gives it, the path it resolves to, why, and the next command.
type ConfinementError struct {
	Key, Value, Resolved, Why, Next string
}

func (e *ConfinementError) Error() string {
	return fmt.Sprintf("driver.json %s = %q resolves to %s, which %s\n  next: %s", e.Key, e.Value, e.Resolved, e.Why, e.Next)
}

// confinedSecretsPath resolves secrets_file with every symlink evaluated and
// returns that path when it lies inside the install root. A file that does not
// exist is not refused here (the keys may come from the environment): its
// lexical path is returned, and LoadSecrets finds no file there.
func (c *Config) confinedSecretsPath() (string, error) {
	if c.SecretsFile == "" {
		return "", nil // no secrets file: LoadSecrets finds none, and the keys come from the environment
	}
	p := c.abs(c.SecretsFile)
	real, rootReal, err := c.resolve(p)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return "", err
	}
	if !insideDir(rootReal, real) {
		return "", &ConfinementError{Key: "secrets_file", Value: c.SecretsFile, Resolved: real,
			Why: "is outside the install root " + rootReal + ". driverd reads its API keys only from a file inside " +
				"the install root.",
			Next: fmt.Sprintf("put the keys in %s (chmod 600) and set \"secrets_file\" to \"var/secrets.txt\" "+
				"(sudoedit %s), or set them in the environment, then start driverd -root %s again",
				filepath.Join(ident.MutableDir(rootReal), "secrets.txt"), filepath.Join(c.Root, "driver.json"), c.Root)}
	}
	return real, nil
}

// confinedPromptPath resolves system_prompt_file with every symlink evaluated
// and returns that path when it lies inside the install root, outside var/, and
// is not the secrets file. A file that does not exist returns an error that
// errors.Is(fs.ErrNotExist) matches.
func (c *Config) confinedPromptPath() (string, error) {
	real, rootReal, err := c.resolve(c.abs(c.SystemPromptFile))
	if err != nil {
		return "", err
	}
	if !insideDir(rootReal, real) {
		return "", c.promptRefusal(real, "is outside the install root "+rootReal+". The system prompt is served to "+
			"every local user through GET /api/system and sent to the provider with every turn, so driverd reads it "+
			"only from inside the install root.")
	}
	mutable := ident.MutableDir(rootReal)
	if m, err := filepath.EvalSymlinks(mutable); err == nil {
		mutable = m
	}
	if insideDir(mutable, real) {
		return "", c.promptRefusal(real, "is inside "+mutable+", the daemon's own directory: the daemon and its agent "+
			"write there, and the secrets file is there, so driverd never takes the system prompt from var/.")
	}
	if fi, err := os.Stat(real); err == nil && c.isSecretsFile(fi) {
		return "", c.promptRefusal(real, c.isTheSecretsFile())
	}
	return real, nil
}

func (c *Config) promptRefusal(resolved, why string) error {
	path := filepath.Join(c.Root, "driver.json")
	return &ConfinementError{Key: "system_prompt_file", Value: c.SystemPromptFile, Resolved: resolved, Why: why,
		Next: fmt.Sprintf("point \"system_prompt_file\" at a file inside %s and outside var/, such as "+
			"identity/prompts/main.md, the prompt make install copied (sudoedit %s), then start driverd -root %s again",
			c.Root, path, c.Root)}
}

// resolve evaluates every symlink in p and in the install root.
func (c *Config) resolve(p string) (real, rootReal string, err error) {
	rootReal, err = filepath.EvalSymlinks(c.Root)
	if err != nil {
		return "", "", err
	}
	real, err = filepath.EvalSymlinks(p)
	return real, rootReal, err
}

// isSecretsFile reports whether fi is the file secrets_file names (the same
// file, through any path or link).
func (c *Config) isSecretsFile(fi os.FileInfo) bool {
	if c.SecretsFile == "" {
		return false
	}
	si, err := os.Stat(c.abs(c.SecretsFile))
	return err == nil && os.SameFile(fi, si)
}

// insideDir reports whether p is dir or a path beneath it (filepath.Rel, not a
// string prefix: <root>/var-old is not inside <root>/var).
func insideDir(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// isTheSecretsFile is the reason given when the system prompt is the secrets file, by any path or link.
func (c *Config) isTheSecretsFile() string {
	return fmt.Sprintf("is the secrets file driver.json names (secrets_file = %q): the system prompt is served to every "+
		"local user through GET /api/system and sent to the provider with every turn.", c.SecretsFile)
}

// LoadSecrets parses the "Provider: key" file. Environment variables win over
// the file, so a shell can point one run at a different account without edits.
//
// The file is the only place keys live on disk; it is git-ignored, and no key
// is ever written into the transcript, the DAG or the metrics stream.
//
// ⛔ A FILE ITS GROUP OR OTHER USERS HAVE ANY PERMISSION ON IS REFUSED, as ssh
// refuses a private key others can read: the keys spend the account's credit.
// Measured before this check: a var/secrets.txt made by hand under umask 022
// was 0644, the daemon ran on it, and a member of the operator group read it
// (var/ lets the group reach its entries by name). The mode is read from the
// file that was opened, then the keys from the same descriptor. No file is not
// an error: the keys may all come from the environment.
func LoadSecrets(path string) (map[string]string, error) {
	out := map[string]string{}
	b, err := readOwnerOnly(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, key, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		switch name {
		case "grok":
			name = "xai"
		case "google":
			name = "gemini"
		case "claude":
			name = "anthropic"
		}
		out[name] = key
	}
	for provider, env := range map[string]string{
		"anthropic": "ANTHROPIC_API_KEY",
		"deepseek":  "DEEPSEEK_API_KEY",
		"xai":       "XAI_API_KEY",
		"gemini":    "GEMINI_API_KEY",
	} {
		if v := os.Getenv(env); v != "" {
			out[provider] = v
		}
	}
	return out, nil
}

// readOwnerOnly reads the file at path after checking, on the open file, that
// neither its group nor other users have any permission on it. A file that does
// not exist returns the open's own error, so os.IsNotExist still answers.
func readOwnerOnly(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if perm := fi.Mode().Perm(); perm&0o077 != 0 {
		return nil, fmt.Errorf("the secrets file %s has mode %04o: its group or other users have permissions on it, "+
			"and it holds the API keys. driverd refuses a secrets file anyone but its owner can open, as ssh refuses "+
			"a private key others can read.\n  next: chmod 600 %s, then start driverd again", path, uint32(perm), path)
	}
	return io.ReadAll(f)
}

// Redact renders a key as a fingerprint safe to log: enough to tell two keys
// apart, never enough to use one.
func Redact(key string) string {
	if len(key) <= 12 {
		return "…"
	}
	return key[:6] + "…" + key[len(key)-4:]
}
