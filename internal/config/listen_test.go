package config

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
)

// standInResolver replaces the listen host resolver for one test with a table: each name resolves to its addresses,
// and a name the table lacks does not resolve.
func standInResolver(t *testing.T, table map[string][]string) {
	t.Helper()
	prev := lookupListenHost
	lookupListenHost = func(_ context.Context, host string) ([]net.IPAddr, error) {
		addrs, ok := table[strings.ToLower(host)]
		if !ok {
			return nil, errors.New("no such host (stand-in resolver)")
		}
		var out []net.IPAddr
		for _, a := range addrs {
			out = append(out, net.IPAddr{IP: net.ParseIP(a)})
		}
		return out, nil
	}
	t.Cleanup(func() { lookupListenHost = prev })
}

// THE LISTEN ADDRESS IS LOOPBACK OR THE DAEMON DOES NOT START. The API has no authentication, so the address is its
// whole fence: measured before this check, a member of the operator group set driver.json's listen to 0.0.0.0:8178 and
// the daemon listened on every address at its next start.
func TestCheckListenAcceptsOnlyALoopbackAddress(t *testing.T) {
	standInResolver(t, map[string][]string{"localhost": {"127.0.0.1", "::1"}, "example.com": {"93.184.215.14"}})
	for _, addr := range []string{"127.0.0.1:8178", "127.0.0.2:9000", "127.255.255.254:1", "[::1]:8178",
		"[::ffff:127.0.0.1]:8178", "127.0.0.1:65535"} {
		got, err := CheckListen("driver.json listen", addr, "the fix")
		if err != nil {
			t.Errorf("CheckListen refused the loopback address %q: %v", addr, err)
		} else if got != addr {
			t.Errorf("CheckListen(%q) returned %q to listen on, want the address itself", addr, got)
		}
	}
	for _, addr := range []string{"0.0.0.0:8178", ":8178", "[::]:8178", "192.168.1.5:8178", "10.0.0.1:80", "[fe80::1]:8178",
		"[::ffff:0.0.0.0]:8178", "[::ffff:10.0.0.1]:8178", "example.com:8178", "localhost.example.com:8178",
		"128.0.0.1:8178", "", "127.0.0.1", "localhost", "[::1]"} {
		got, err := CheckListen("driver.json listen", addr, "set it to 127.0.0.1:8178")
		if err == nil {
			t.Errorf("CheckListen accepted %q (to listen on %q), which is not a loopback host:port", addr, got)
			continue
		}
		if got != "" {
			t.Errorf("CheckListen refused %q and still returned %q to listen on", addr, got)
		}
		for _, says := range []string{"driver.json listen", `"` + addr + `"`, "no authentication", "127.0.0.0/8 or ::1",
			"next: set it to 127.0.0.1:8178"} {
			if !strings.Contains(err.Error(), says) {
				t.Errorf("the refusal of %q does not say %q: %v", addr, says, err)
			}
		}
	}
}

// LOCALHOST IS RESOLVED, AND EVERY ADDRESS IT RESOLVES TO MUST BE LOOPBACK. The name used to be accepted as it stood:
// with /etc/hosts mapping localhost to 0.0.0.0 (root's file), the daemon listened on every address (measured in a
// container). The address returned is the one the daemon listens on, so the name is not resolved again. localhost is
// the only name the check resolves: every other name is refused before it is resolved
// (TestCheckListenRefusesEveryNameButLocalhost).
func TestCheckListenResolvesANameAndReturnsTheAddressItChecked(t *testing.T) {
	cases := []struct {
		name, addr string
		table      map[string][]string
		want       string // "" = refused
		says       []string
	}{
		{"localhost as usual", "localhost:8178", map[string][]string{"localhost": {"127.0.0.1", "::1"}}, "127.0.0.1:8178", nil},
		{"localhost, IPv6 listed first", "localhost:8178", map[string][]string{"localhost": {"::1", "127.0.0.1"}}, "127.0.0.1:8178", nil},
		{"localhost that resolves only to ::1", "localhost:9000", map[string][]string{"localhost": {"::1"}}, "[::1]:9000", nil},
		{"LOCALHOST in 127.0.0.0/8", "LOCALHOST:8178", map[string][]string{"localhost": {"127.0.0.3"}}, "127.0.0.3:8178", nil},
		{"localhost mapped to 0.0.0.0", "localhost:8178", map[string][]string{"localhost": {"0.0.0.0"}}, "",
			[]string{`"localhost:8178"`, "resolves to 0.0.0.0", "0.0.0.0 is not a loopback address"}},
		{"localhost mapped to :: as well", "localhost:8178", map[string][]string{"localhost": {"127.0.0.1", "::"}}, "",
			[]string{"resolves to 127.0.0.1, ::", ":: is not a loopback address"}},
		{"localhost with one address outside loopback", "localhost:8178", map[string][]string{"localhost": {"127.0.0.1", "10.9.8.7"}}, "",
			[]string{"resolves to 127.0.0.1, 10.9.8.7", "10.9.8.7 is not a loopback address"}},
		{"localhost that does not resolve", "localhost:8178", map[string][]string{}, "", []string{"did not resolve", "no such host"}},
		{"localhost that resolves to nothing", "localhost:8178", map[string][]string{"localhost": {}}, "", []string{"resolved to no address"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			standInResolver(t, tc.table)
			got, err := CheckListen("the -listen flag", tc.addr, "start driverd with -listen 127.0.0.1:8178")
			if tc.want != "" {
				if err != nil || got != tc.want {
					t.Fatalf("CheckListen(%q) = %q, %v; want %q to listen on", tc.addr, got, err, tc.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("CheckListen(%q) accepted it, to listen on %q", tc.addr, got)
			}
			if got != "" {
				t.Errorf("CheckListen refused %q and still returned %q to listen on", tc.addr, got)
			}
			for _, says := range append(tc.says, "the -listen flag", "next: start driverd with -listen 127.0.0.1:8178") {
				if !strings.Contains(err.Error(), says) {
					t.Errorf("the refusal does not say %q: %v", says, err)
				}
			}
		})
	}
}

// EVERY NAME BUT LOCALHOST IS REFUSED, WHATEVER IT RESOLVES TO. The API's guard (internal/server, hostIsOurs and
// ownOrigin) accepts a request whose Host is the listen address's host, and "http://" + that Host as the daemon's own
// origin. Measured before this rule, in a container whose /etc/hosts mapped r6d-public.example to 127.0.0.1: the daemon
// started with listen = r6d-public.example:8178, and requests carrying that Host and Origin, as a page served from that
// name sends once DNS rebinding points the name at this machine, read the transcript and sent a turn to the provider.
// A name an attacker can rebind resolves to loopback whenever the attacker wants it to, so the resolver cannot be the
// judge: a name other than localhost is refused before it is resolved. The stand-in resolver here answers 127.0.0.1
// for every name, so each case below would start if the check asked it.
func TestCheckListenRefusesEveryNameButLocalhost(t *testing.T) {
	lookups := 0
	prev := lookupListenHost
	lookupListenHost = func(_ context.Context, host string) ([]net.IPAddr, error) {
		lookups++
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	t.Cleanup(func() { lookupListenHost = prev })
	for _, tc := range []struct{ addr, host string }{
		{"r6d-public.example:8178", "r6d-public.example"},
		{"lo6:9000", "lo6"},
		{"LoName:8178", "LoName"},
		{"localhost.:8178", "localhost."},
		{"localhost.localdomain:8178", "localhost.localdomain"},
		{"ip6-localhost:8178", "ip6-localhost"},
		{"localhost.example.com:8178", "localhost.example.com"},
		{"127.0.0.1.attacker.example:8178", "127.0.0.1.attacker.example"},
		{"[::1%lo]:8178", "::1%lo"},
		// U+017F LATIN SMALL LETTER LONG S folds to "s" under Unicode simple case folding, so
		// strings.EqualFold took these as localhost and resolved them.
		{"localho\u017ft:8178", "localho\u017ft"},
		{"LOCALHO\u017fT:8178", "LOCALHO\u017fT"},
	} {
		t.Run(tc.addr, func(t *testing.T) {
			lookups = 0
			got, err := CheckListen("driver.json listen", tc.addr, `set "listen" to "127.0.0.1:8178"`)
			if err == nil {
				t.Fatalf("CheckListen accepted %q, to listen on %q: every address it resolves to is loopback, and it is not localhost", tc.addr, got)
			}
			if got != "" {
				t.Errorf("CheckListen refused %q and still returned %q to listen on", tc.addr, got)
			}
			for _, says := range []string{`driver.json listen = "` + tc.addr + `"`, `has the host "` + tc.host + `"`,
				"must be an IP literal with no zone, such as 127.0.0.1 or ::1, or localhost", "DNS rebinding",
				"no authentication", `next: set "listen" to "127.0.0.1:8178"`} {
				if !strings.Contains(err.Error(), says) {
					t.Errorf("the refusal of %q does not say %q: %v", tc.addr, says, err)
				}
			}
			if lookups != 0 {
				t.Errorf("CheckListen resolved %q (%d lookups) before refusing it: the refusal must not depend on what the name resolves to", tc.addr, lookups)
			}
		})
	}
	// The flag is held to the same rule, and its refusal names the flag.
	got, err := CheckListen("the -listen flag", "r6d-public.example:8178", "start driverd with -listen 127.0.0.1:8178")
	if err == nil || got != "" {
		t.Fatalf("-listen r6d-public.example:8178 gave %q, %v; want it refused", got, err)
	}
	for _, says := range []string{`the -listen flag = "r6d-public.example:8178"`, "or localhost", "next: start driverd with -listen 127.0.0.1:8178"} {
		if !strings.Contains(err.Error(), says) {
			t.Errorf("the refusal of -listen does not say %q: %v", says, err)
		}
	}
}

// A PORT NOBODY CHOSE IS REFUSED. net.Listen takes an empty port, or 0, as "any free port", and a name such as http
// as a service to look up: with listen set to localhost: (returned as 127.0.0.1:) or 127.0.0.1:0 the check accepted
// it, and net.Listen bound a port the system picked (measured with the stand-in resolver on an earlier version of
// the tree), which neither the web UI's address nor the terminal client's default names. The port must be a decimal
// number from 1 to 65535, and a bad one is refused before localhost is resolved. The stand-in resolver here answers
// 127.0.0.1 for every name, so each localhost case below would start if the check asked it.
func TestCheckListenRefusesAPortNobodyChose(t *testing.T) {
	lookups := 0
	prev := lookupListenHost
	lookupListenHost = func(_ context.Context, host string) ([]net.IPAddr, error) {
		lookups++
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	t.Cleanup(func() { lookupListenHost = prev })
	for _, tc := range []struct{ addr, says string }{
		{"localhost:", "has an empty port"},
		{"LOCALHOST:", "has an empty port"},
		{"localhost:0", `has the port "0"`},
		{"127.0.0.1:", "has an empty port"},
		{"127.0.0.1:0", `has the port "0"`},
		{"127.0.0.1:00000", `has the port "00000"`},
		{"[::1]:", "has an empty port"},
		{"[::1]:0", `has the port "0"`},
		{"127.0.0.1:65536", `has the port "65536"`},
		{"127.0.0.1:99999999999999999999", `has the port "99999999999999999999"`},
		{"127.0.0.1:-1", `has the port "-1"`},
		{"127.0.0.1:+8178", `has the port "+8178"`},
		{"127.0.0.1:http", `has the port "http"`},
		{"localhost:http", `has the port "http"`},
		{"127.0.0.1: 8178", `has the port " 8178"`},
		{"127.0.0.1:8178 ", `has the port "8178 "`},
		{"127.0.0.1:0x1F", `has the port "0x1F"`},
		{"127.0.0.1:８１７８", "has the port \"８１７８\""}, // FULLWIDTH DIGITs
	} {
		t.Run(tc.addr, func(t *testing.T) {
			lookups = 0
			got, err := CheckListen("driver.json listen", tc.addr, `set "listen" to "127.0.0.1:8178"`)
			if err == nil {
				t.Fatalf("CheckListen accepted %q, to listen on %q: its port is not a decimal number from 1 to 65535", tc.addr, got)
			}
			if got != "" {
				t.Errorf("CheckListen refused %q and still returned %q to listen on", tc.addr, got)
			}
			for _, says := range []string{`driver.json listen = "` + tc.addr + `"`, tc.says,
				"a decimal number from 1 to 65535", "a port nobody chose", `next: set "listen" to "127.0.0.1:8178"`} {
				if !strings.Contains(err.Error(), says) {
					t.Errorf("the refusal of %q does not say %q: %v", tc.addr, says, err)
				}
			}
			if lookups != 0 {
				t.Errorf("CheckListen resolved %q (%d lookups) before refusing its port", tc.addr, lookups)
			}
		})
	}
	// The two ends of the range, and a port written with a leading zero, which is still a decimal number.
	for _, addr := range []string{"127.0.0.1:1", "127.0.0.1:65535", "[::1]:65535", "127.0.0.1:08178"} {
		if got, err := CheckListen("the -listen flag", addr, "the fix"); err != nil || got != addr {
			t.Errorf("CheckListen(%q) = %q, %v; want it accepted as it stands", addr, got, err)
		}
	}
	if got, err := CheckListen("the -listen flag", "localhost:1", "the fix"); err != nil || got != "127.0.0.1:1" {
		t.Errorf(`CheckListen("localhost:1") = %q, %v; want 127.0.0.1:1`, got, err)
	}
}

// BRACKETS GO AROUND AN IPv6 ADDRESS AND NOTHING ELSE. net.SplitHostPort takes the brackets off any host before a
// port, whatever they hold, so the check took [127.0.0.1]:8178 as it takes 127.0.0.1:8178 and returned it as given, to
// listen on, and resolved [localhost]:8178 as localhost (measured on an earlier version of the tree, the check alone),
// while the API's guard refuses a Host that puts brackets around anything but an IPv6 address (internal/server,
// hostIsOurs). Each refusal names the address without the brackets, and comes before localhost is resolved. The
// stand-in resolver here answers 127.0.0.1 for every name, so each localhost case below would start if the check
// asked it.
func TestCheckListenRefusesBracketsAroundAnythingButAnIPv6Address(t *testing.T) {
	lookups := 0
	prev := lookupListenHost
	lookupListenHost = func(_ context.Context, host string) ([]net.IPAddr, error) {
		lookups++
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	t.Cleanup(func() { lookupListenHost = prev })
	for _, tc := range []struct{ addr, host, write string }{
		{"[127.0.0.1]:8178", "127.0.0.1", "127.0.0.1:8178"},
		{"[127.0.0.2]:9000", "127.0.0.2", "127.0.0.2:9000"},
		{"[localhost]:8178", "localhost", "localhost:8178"},
		{"[LOCALHOST]:8178", "LOCALHOST", "LOCALHOST:8178"},
	} {
		t.Run(tc.addr, func(t *testing.T) {
			lookups = 0
			got, err := CheckListen("driver.json listen", tc.addr, `set "listen" to "127.0.0.1:8178"`)
			if err == nil {
				t.Fatalf("CheckListen accepted %q, to listen on %q: its brackets hold no IPv6 address", tc.addr, got)
			}
			if got != "" {
				t.Errorf("CheckListen refused %q and still returned %q to listen on", tc.addr, got)
			}
			for _, says := range []string{`driver.json listen = "` + tc.addr + `"`, `has the host "` + tc.host + `" in brackets`,
				"brackets go only around an IPv6 address, such as [::1]:8178", "write " + tc.write + " instead",
				`next: set "listen" to "127.0.0.1:8178"`} {
				if !strings.Contains(err.Error(), says) {
					t.Errorf("the refusal of %q does not say %q: %v", tc.addr, says, err)
				}
			}
			if lookups != 0 {
				t.Errorf("CheckListen resolved %q (%d lookups) before refusing its brackets", tc.addr, lookups)
			}
		})
	}
	// An IPv6 address keeps its brackets, as it must, and is returned as given.
	for _, addr := range []string{"[::1]:8178", "[::ffff:127.0.0.1]:8178", "[0:0:0:0:0:0:0:1]:8178"} {
		if got, err := CheckListen("the -listen flag", addr, "the fix"); err != nil || got != addr {
			t.Errorf("CheckListen(%q) = %q, %v; want it accepted as it stands", addr, got, err)
		}
	}
	// Brackets around a host the host rule refuses are refused by that rule, as before.
	for _, addr := range []string{"[10.0.0.1]:8178", "[example.com]:8178", "[::1%lo]:8178", "[]:8178"} {
		if got, err := CheckListen("the -listen flag", addr, "the fix"); err == nil || got != "" {
			t.Errorf("CheckListen(%q) = %q, %v; want it refused", addr, got, err)
		}
	}
}

// EqualFoldASCII folds A-Z to a-z and nothing else. Each false row is a pair some other comparison takes as
// equal: strings.EqualFold (U+017F and "s", U+212A KELVIN SIGN and "k", "\u00e9" and "\u00c9"), a comparison that
// ignores the 0x20 bit of every byte ("[" and "{", "@" and "`"), or one that compares only a prefix.
func TestEqualFoldASCIIFoldsOnlyASCIILetters(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"localhost", "localhost", true},
		{"localhost", "LOCALHOST", true},
		{"LocalHost", "lOCALhOST", true},
		{"", "", true},
		{"a\x00b", "A\x00B", true},
		{"localhost", "localho\u017ft", false},
		{"LOCALHOST", "LOCALHO\u017fT", false},
		{"k", "\u212a", false},
		{"\u00e9", "\u00c9", false},
		{"[", "{", false},
		{"@", "`", false},
		{"localhost", "localhos", false},
		{"localhos", "localhost", false},
		{"localhost", "", false},
	} {
		if got := EqualFoldASCII(c.a, c.b); got != c.want {
			t.Errorf("EqualFoldASCII(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
		if got := EqualFoldASCII(c.b, c.a); got != c.want {
			t.Errorf("EqualFoldASCII(%q, %q) = %v, want %v (the arguments the other way round)", c.b, c.a, got, c.want)
		}
	}
	// Every pair of single bytes, against foldReference (below): the same byte, or one of the 26 letters in its two
	// cases, the letters spelled out rather than taken as a range. Of the 65,536 pairs, 308 are equal: each byte with
	// itself, and each letter with its other case, in both orders.
	equal, wrong := 0, 0
	for a := 0; a < 256; a++ {
		for b := 0; b < 256; b++ {
			x, y := byte(a), byte(b)
			want := foldReference(x, y)
			if want {
				equal++
			}
			if got := EqualFoldASCII(string([]byte{x}), string([]byte{y})); got != want {
				if wrong++; wrong <= 10 {
					t.Errorf("EqualFoldASCII(%q, %q) = %v, want %v", []byte{x}, []byte{y}, got, want)
				}
			}
		}
	}
	if wrong > 10 {
		t.Errorf("and %d more pairs of bytes", wrong-10)
	}
	if equal != 256+2*26 {
		t.Errorf("the reference takes %d pairs of bytes as equal, want %d", equal, 256+2*26)
	}
}

// foldReference is the tests' own answer for one pair of bytes: equal when they are the same byte, or one of the 26
// letters in its two cases, the letters spelled out rather than taken as a range.
func foldReference(x, y byte) bool {
	const upper, lower = "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "abcdefghijklmnopqrstuvwxyz"
	if x == y {
		return true
	}
	if i := strings.IndexByte(upper, x); i >= 0 && lower[i] == y {
		return true
	}
	i := strings.IndexByte(upper, y)
	return i >= 0 && lower[i] == x
}

// EqualFoldASCII compares every position. A review found that the test above fences the fold of
// each single byte but not the loop over positions: with the loop stopped after the first 8 bytes, or after the first
// 2, the unprivileged set passed, and the guard took Host localhosz:8178 (after 2 bytes, loopy.org:8178 too) as
// localhost, and Origin http://1x.attacker.io (after 2 bytes, https://attacker.exam too) as the daemon's own
// http://127.0.0.1:8178. Those pairs are the first rows here. Then every length from 1 to 64 bytes: a string of that
// length, cut from one that holds letters of both cases, digits and punctuation, against a copy with one position
// replaced by each of the 256 bytes in turn, so that the two differ at that position alone. The answer, in both
// orders, must be foldReference's for that one pair of bytes.
func TestEqualFoldASCIIComparesEveryPosition(t *testing.T) {
	for _, c := range []struct{ a, b string }{
		{"localhost", "localhosz"},
		{"localhost", "loopy.org"},
		{"http://127.0.0.1:8178", "http://127.0.0.1:8179"},
		{"http://127.0.0.1:8178", "http://1x.attacker.io"},
		{"http://127.0.0.1:8178", "https://attacker.exam"},
	} {
		if EqualFoldASCII(c.a, c.b) || EqualFoldASCII(c.b, c.a) {
			t.Errorf("EqualFoldASCII takes %q and %q as equal", c.a, c.b)
		}
	}
	const base = "http://LocalHost.example:8178/api/inject?lineage=0123456789-ABCZ"
	if len(base) != 64 {
		t.Fatalf("the base string has %d bytes, want 64", len(base))
	}
	pairs, equal, wrong := 0, 0, 0
	for n := 1; n <= len(base); n++ {
		a := base[:n]
		buf := []byte(a)
		for p := 0; p < n; p++ {
			for v := 0; v < 256; v++ {
				buf[p] = byte(v)
				b := string(buf)
				want := foldReference(a[p], byte(v))
				pairs++
				if want {
					equal++
				}
				for _, args := range [2][2]string{{a, b}, {b, a}} {
					if got := EqualFoldASCII(args[0], args[1]); got != want {
						if wrong++; wrong <= 10 {
							t.Errorf("EqualFoldASCII(%q, %q) = %v, want %v (%d bytes, differing at position %d alone)", args[0], args[1], got, want, n, p)
						}
					}
				}
			}
			buf[p] = a[p]
		}
	}
	if wrong > 10 {
		t.Errorf("and %d more pairs of strings", wrong-10)
	}
	// 2,080 positions (1 + 2 + ... + 64) times 256 bytes; equal: at each position the byte itself, and its other case
	// when it is a letter (computed apart from this test, by a formula over the positions and by brute force).
	if pairs != 532480 || equal != 3529 {
		t.Errorf("the loop compared %d pairs of strings, %d of them equal by the reference; want 532480 and 3529", pairs, equal)
	}
}
