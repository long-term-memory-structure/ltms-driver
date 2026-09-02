package ident

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// ★ THE FAKE ISSUER IS WHY Open TAKES AN Issuer AS A PARAMETER.
//
// It is the whole reason the third parameter exists: a fake that Open
// constructed from a selector string would not be a fake, it would be a build
// tag — reachable only by rebuilding the binary under a condition production
// never has, which is not a test of production. Injected, it makes revocation,
// unreachability and a wrong-account start into ordinary unit cases against a
// t.TempDir().
//
// It COUNTS ITS CALLS, because "calls Resolve once and Verify once" is a
// property of Open that no return value reveals.
type fakeIssuer struct {
	resolved     Principal
	resolveErr   error
	status       Status
	verifyErr    error
	resolveCalls int
	verifyCalls  int
	verifiedWith []Principal
}

func (f *fakeIssuer) Resolve(context.Context) (Principal, error) {
	f.resolveCalls++
	return f.resolved, f.resolveErr
}

func (f *fakeIssuer) Verify(_ context.Context, p Principal) (Status, error) {
	f.verifyCalls++
	f.verifiedWith = append(f.verifiedWith, p)
	return f.status, f.verifyErr
}

// testPrincipal is the account every fixture below is issued to. Groups is
// populated because it is the reference type one level down inside
// InstallRecord, and a fixture with an empty slice would let a broken deep copy
// pass unnoticed.
func testPrincipal() Principal {
	return Principal{
		Authority: AuthorityLocal,
		Name:      "driver-uspcs",
		ID:        "1000:1000",
		Groups:    []string{"driver", "uspcs"},
	}
}

// testRecord is a VALID root-owned record. Profiles and Origins are both
// non-empty for the same reason Groups is.
func testRecord(t *testing.T) InstallRecord {
	t.Helper()
	u, err := NewUUID()
	if err != nil {
		t.Fatalf("minting a fixture UUID: %v", err)
	}
	return InstallRecord{
		InstallID:     u,
		IssuedAt:      time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC),
		IssuedBy:      "installer@box-a",
		Root:          "/opt/driver",
		Schema:        recordSchema,
		Principal:     testPrincipal(),
		OperatorGroup: "driver-operators",
		AdoptedHead:   "",
		Profiles:      map[string]string{"coder": "generic", "research": "research"},
		Origins:       []string{"https://ui.example"},
	}
}

// testExpectation is the operator-owned claim that AGREES with testRecord.
// Every disagreement case below is written as one edit away from this value, so
// the thing under test is the edit.
func testExpectation() Expectation {
	return Expectation{PrincipalName: "driver-uspcs", Selector: "local", LeaseTTL: 30 * time.Minute}
}

// newRoot lays out an install root the way the elevated installer would:
// identity/ and var/ already present, install.json already written. Open
// creates neither directory, so a fixture that omitted them would be testing
// requireInstalledDir instead of whatever it meant to test.
func newRoot(t *testing.T, rec InstallRecord) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{identityDirName, mutableDirName} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatalf("laying out %s: %v", d, err)
		}
	}
	writeRecord(t, root, rec)
	return root
}

// newRootNoRecord is the install root of a machine where nobody ran the
// installer.
func newRootNoRecord(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{identityDirName, mutableDirName} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatalf("laying out %s: %v", d, err)
		}
	}
	return root
}

func writeRecord(t *testing.T, root string, rec InstallRecord) {
	t.Helper()
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("encoding the fixture record: %v", err)
	}
	if err := os.WriteFile(installRecordPath(root), b, 0o644); err != nil {
		t.Fatalf("writing the fixture record: %v", err)
	}
}

// writeRawRecord puts arbitrary bytes where install.json belongs, for the
// records that must fail to parse at all.
func writeRawRecord(t *testing.T, root, body string) {
	t.Helper()
	if err := os.WriteFile(installRecordPath(root), []byte(body), 0o644); err != nil {
		t.Fatalf("writing the fixture record: %v", err)
	}
}

// agreeingIssuer answers exactly what the record says, so only the case under
// test differs from a clean start.
func agreeingIssuer(status Status) *fakeIssuer {
	return &fakeIssuer{resolved: testPrincipal(), status: status}
}

// openOK opens and fails the test if it did not. The claim is released through
// t.Cleanup rather than a defer, so a fixture cannot leave a locked root behind
// for a later subtest on the same directory.
func openOK(t *testing.T, root string, exp Expectation, iss Issuer) Identity {
	t.Helper()
	id, claim, err := Open(root, exp, iss)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := claim.Release(); err != nil {
			t.Errorf("releasing the claim: %v", err)
		}
	})
	return id
}

// exists is the arm several tests need: a file that must NOT have appeared.
func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err == nil {
		return true
	}
	if !os.IsNotExist(err) {
		t.Fatalf("stat %s: %v", path, err)
	}
	return false
}
