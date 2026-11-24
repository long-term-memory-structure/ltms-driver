package main

import (
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
)

// The daemon judges the address it will listen on, and names where that value came from: driver.json's listen, or
// the -listen flag when one was given (the flag overrides the file, in either direction).
func TestTheListenRefusalNamesItsSeatAndItsFix(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default(root)

	cfg.Listen = "0.0.0.0:8178"
	_, err := checkListen(cfg, false)
	if err == nil {
		t.Fatalf("driver.json listen 0.0.0.0:8178 was accepted")
	}
	path := filepath.Join(root, "driver.json")
	for _, says := range []string{`driver.json listen = "0.0.0.0:8178"`, "sudoedit " + path, "driverd -root " + root} {
		if !strings.Contains(err.Error(), says) {
			t.Errorf("the refusal does not say %q: %v", says, err)
		}
	}

	_, err = checkListen(cfg, true)
	if err == nil {
		t.Fatalf("-listen 0.0.0.0:8178 was accepted")
	}
	for _, says := range []string{`the -listen flag = "0.0.0.0:8178"`, "-listen 127.0.0.1:8178", "without -listen"} {
		if !strings.Contains(err.Error(), says) {
			t.Errorf("the refusal does not say %q: %v", says, err)
		}
	}

	cfg.Listen = "127.0.0.1:8178"
	if got, err := checkListen(cfg, false); err != nil || got != cfg.Listen {
		t.Errorf("the default listen address gave %q, %v; want it to listen there", got, err)
	}
	if got, err := checkListen(cfg, true); err != nil || got != cfg.Listen {
		t.Errorf("-listen 127.0.0.1:8178 gave %q, %v; want it to listen there", got, err)
	}
}

// A listen host that is a name other than localhost is refused from either seat, naming the seat, the value and the
// fix: the API's guard takes the listen host as this daemon's own (config.CheckListen says why). The name is refused
// before it is resolved, so nothing here asks a resolver.
func TestAListenNameOtherThanLocalhostIsRefusedFromEitherSeat(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default(root)
	cfg.Listen = "r6d-public.example:8178"
	path := filepath.Join(root, "driver.json")
	for _, fromFlag := range []bool{false, true} {
		got, err := checkListen(cfg, fromFlag)
		if err == nil || got != "" {
			t.Fatalf("listen r6d-public.example:8178 (from the flag: %v) gave %q, %v; want it refused", fromFlag, got, err)
		}
		says := []string{`driver.json listen = "r6d-public.example:8178"`, "sudoedit " + path, "driverd -root " + root}
		if fromFlag {
			says = []string{`the -listen flag = "r6d-public.example:8178"`, "-listen 127.0.0.1:8178", "without -listen"}
		}
		for _, s := range append(says, "must be an IP literal with no zone, such as 127.0.0.1 or ::1, or localhost") {
			if !strings.Contains(err.Error(), s) {
				t.Errorf("the refusal (from the flag: %v) does not say %q: %v", fromFlag, s, err)
			}
		}
	}
}

// A listen port that is empty or 0 is refused from either seat, naming the seat, the value and the fix: net.Listen
// would bind a port the system picked, one nobody chose. localhost: is refused before localhost is resolved.
func TestAListenPortNobodyChoseIsRefusedFromEitherSeat(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default(root)
	path := filepath.Join(root, "driver.json")
	for _, listen := range []string{"127.0.0.1:0", "localhost:", "[::1]:"} {
		cfg.Listen = listen
		for _, fromFlag := range []bool{false, true} {
			got, err := checkListen(cfg, fromFlag)
			if err == nil || got != "" {
				t.Fatalf("listen %s (from the flag: %v) gave %q, %v; want it refused", listen, fromFlag, got, err)
			}
			says := []string{`driver.json listen = "` + listen + `"`, "sudoedit " + path, "driverd -root " + root}
			if fromFlag {
				says = []string{`the -listen flag = "` + listen + `"`, "-listen 127.0.0.1:8178", "without -listen"}
			}
			for _, s := range append(says, "a decimal number from 1 to 65535") {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("the refusal of %s (from the flag: %v) does not say %q: %v", listen, fromFlag, s, err)
				}
			}
		}
	}
}

// A listen host in brackets that is not an IPv6 address is refused from either seat, naming the seat, the value, the
// address to write and the fix: the API's guard refuses a Host that puts brackets around anything else
// (config.CheckListen says why). An IPv6 address in brackets is still accepted from both. Nothing here reaches a
// resolver: localhost in brackets is refused before it is resolved.
func TestAListenHostInBracketsIsRefusedFromEitherSeatUnlessItIsAnIPv6Address(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default(root)
	path := filepath.Join(root, "driver.json")
	for _, tc := range []struct{ listen, write string }{{"[127.0.0.1]:8178", "127.0.0.1:8178"}, {"[localhost]:8178", "localhost:8178"}} {
		cfg.Listen = tc.listen
		for _, fromFlag := range []bool{false, true} {
			got, err := checkListen(cfg, fromFlag)
			if err == nil || got != "" {
				t.Fatalf("listen %s (from the flag: %v) gave %q, %v; want it refused", tc.listen, fromFlag, got, err)
			}
			says := []string{`driver.json listen = "` + tc.listen + `"`, "sudoedit " + path, "driverd -root " + root}
			if fromFlag {
				says = []string{`the -listen flag = "` + tc.listen + `"`, "-listen 127.0.0.1:8178", "without -listen"}
			}
			for _, s := range append(says, "in brackets", "write "+tc.write+" instead") {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("the refusal of %s (from the flag: %v) does not say %q: %v", tc.listen, fromFlag, s, err)
				}
			}
		}
	}
	cfg.Listen = "[::1]:8178"
	for _, fromFlag := range []bool{false, true} {
		if got, err := checkListen(cfg, fromFlag); err != nil || got != cfg.Listen {
			t.Errorf("listen [::1]:8178 (from the flag: %v) gave %q, %v; want the daemon to listen there", fromFlag, got, err)
		}
	}
}

// THE ARMS LISTEN ON A PORT THEY CHOSE. runDriverd and startDriverd used to start the daemon with -listen 127.0.0.1:0
// for a free port; the daemon refuses port 0 now, so they pick a free loopback port themselves (freeLoopbackAddr).
// The four arms that reach the daemon's listen step need an install root and passwordless sudo, so this checks the
// address they hand over without them: the daemon's own check accepts it as it stands, and it can be listened on.
func TestTheArmsHandTheDaemonAListenAddressItAccepts(t *testing.T) {
	cfg := config.Default(t.TempDir())
	for i := 0; i < 3; i++ {
		cfg.Listen = freeLoopbackAddr(t)
		got, err := checkListen(cfg, true)
		if err != nil || got != cfg.Listen {
			t.Fatalf("the arms' address %q gave %q, %v; want the daemon to listen on it as it stands", cfg.Listen, got, err)
		}
		ln, err := net.Listen("tcp", got)
		if err != nil {
			t.Fatalf("listening on the arms' address %s: %v", got, err)
		}
		_ = ln.Close()
	}
}
