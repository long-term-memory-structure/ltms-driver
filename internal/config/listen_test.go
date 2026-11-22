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
		"[::ffff:127.0.0.1]:8178", "127.0.0.1:0"} {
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

// A NAME IS RESOLVED, AND EVERY ADDRESS IT RESOLVES TO MUST BE LOOPBACK. The name localhost used to be accepted as it
// stood: with /etc/hosts mapping localhost to 0.0.0.0 (root's file), the daemon listened on every address (measured in
// a container). The address returned is the one the daemon listens on, so the name is not resolved again.
func TestCheckListenResolvesANameAndReturnsTheAddressItChecked(t *testing.T) {
	cases := []struct {
		name, addr string
		table      map[string][]string
		want       string // "" = refused
		says       []string
	}{
		{"localhost as usual", "localhost:8178", map[string][]string{"localhost": {"127.0.0.1", "::1"}}, "127.0.0.1:8178", nil},
		{"localhost, IPv6 listed first", "localhost:8178", map[string][]string{"localhost": {"::1", "127.0.0.1"}}, "127.0.0.1:8178", nil},
		{"a name that resolves only to ::1", "lo6:9000", map[string][]string{"lo6": {"::1"}}, "[::1]:9000", nil},
		{"a name in 127.0.0.0/8", "LoName:8178", map[string][]string{"loname": {"127.0.0.3"}}, "127.0.0.3:8178", nil},
		{"localhost mapped to 0.0.0.0", "localhost:8178", map[string][]string{"localhost": {"0.0.0.0"}}, "",
			[]string{`"localhost:8178"`, "resolves to 0.0.0.0", "0.0.0.0 is not a loopback address"}},
		{"localhost mapped to :: as well", "localhost:8178", map[string][]string{"localhost": {"127.0.0.1", "::"}}, "",
			[]string{"resolves to 127.0.0.1, ::", ":: is not a loopback address"}},
		{"a name with one address outside loopback", "mixed:8178", map[string][]string{"mixed": {"127.0.0.1", "10.9.8.7"}}, "",
			[]string{"resolves to 127.0.0.1, 10.9.8.7", "10.9.8.7 is not a loopback address"}},
		{"a name that does not resolve", "nowhere:8178", map[string][]string{}, "", []string{"did not resolve", "no such host"}},
		{"a name that resolves to nothing", "empty:8178", map[string][]string{"empty": {}}, "", []string{"resolved to no address"}},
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
