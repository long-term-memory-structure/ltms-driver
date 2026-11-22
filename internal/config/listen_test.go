package config

import (
	"strings"
	"testing"
)

// THE LISTEN ADDRESS IS LOOPBACK OR THE DAEMON DOES NOT START. The API has no authentication, so the address is its
// whole fence: measured before this check, a member of the operator group set driver.json's listen to 0.0.0.0:8178 and
// the daemon listened on every address at its next start.
func TestCheckListenAcceptsOnlyALoopbackAddress(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8178", "127.0.0.2:9000", "127.255.255.254:1", "[::1]:8178", "localhost:8178",
		"LOCALHOST:8178", "[::ffff:127.0.0.1]:8178", "127.0.0.1:0"} {
		if err := CheckListen("driver.json listen", addr, "the fix"); err != nil {
			t.Errorf("CheckListen refused the loopback address %q: %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:8178", ":8178", "[::]:8178", "192.168.1.5:8178", "10.0.0.1:80", "[fe80::1]:8178",
		"example.com:8178", "localhost.example.com:8178", "128.0.0.1:8178", "", "127.0.0.1", "localhost", "[::1]"} {
		err := CheckListen("driver.json listen", addr, "set it to 127.0.0.1:8178")
		if err == nil {
			t.Errorf("CheckListen accepted %q, which is not a loopback host:port", addr)
			continue
		}
		for _, says := range []string{"driver.json listen", `"` + addr + `"`, "no authentication", "127.0.0.0/8, ::1 or localhost",
			"next: set it to 127.0.0.1:8178"} {
			if !strings.Contains(err.Error(), says) {
				t.Errorf("the refusal of %q does not say %q: %v", addr, says, err)
			}
		}
	}
}
