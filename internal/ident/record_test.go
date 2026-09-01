package ident

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
)

// ★★ THE DEEP COPY, TESTED BY MUTATING THE CLONE ITSELF.
//
// ⚠ The failure this test is written against is not "the copy is shallow". It
// is a TEST that reads green over a shallow copy, and it has now been found
// twice in this tree by mutation — once where both arms of an assertion were
// the same value, and once where every arm went through an accessor that clones
// independently, so a SECOND clone masked the one under test.
//
// So: the returned record's map and slices are mutated DIRECTLY, and nothing
// in the mutation path clones anything. Then the record is read back by two
// INDEPENDENT instruments — a second Record(), and the bytes on disk — and both
// must be untouched. If dropping the clone in InstallRecord.clone does not turn
// this test red, this test is not testing the clone.
func TestRecordIsADeepCopyOfTheRootOwnedRecord(t *testing.T) {
	rec := testRecord(t)
	root := newRoot(t, rec)
	id := openOK(t, root, testExpectation(), agreeingIssuer(StatusValid))

	got := id.Record()

	// MUTATE THE RETURNED VALUE. No accessor, no helper, no second copy: these
	// four writes go straight through the map header and the slice headers the
	// caller was handed.
	got.Profiles["coder"] = "clobbered"   // overwrite an existing key
	got.Profiles["operator"] = "operator" // add one that was never issued
	delete(got.Profiles, "research")      // and remove one that was
	got.Origins[0] = "https://attacker.example"
	got.Principal.Groups[0] = "wheel"

	// INSTRUMENT ONE — a second Record().
	second := id.Record()
	if second.Profiles["coder"] != rec.Profiles["coder"] {
		t.Errorf("Profiles[\"coder\"] is %q after mutating a returned record, want %q — the map header was shared",
			second.Profiles["coder"], rec.Profiles["coder"])
	}
	if _, added := second.Profiles["operator"]; added {
		t.Error("a profile written into a returned record appeared in the install record — the substrate just issued itself a role")
	}
	if _, kept := second.Profiles["research"]; !kept {
		t.Error("a profile deleted from a returned record disappeared from the install record")
	}
	if second.Origins[0] != rec.Origins[0] {
		t.Errorf("Origins[0] is %q after mutating a returned record, want %q — a set the substrate can widen is a set the substrate issued",
			second.Origins[0], rec.Origins[0])
	}
	if second.Principal.Groups[0] != rec.Principal.Groups[0] {
		t.Errorf("Principal.Groups[0] is %q after mutating a returned record, want %q — the reference type ONE LEVEL DOWN was shared",
			second.Principal.Groups[0], rec.Principal.Groups[0])
	}

	// INSTRUMENT TWO — the bytes the installer wrote. This one shares no code
	// with Record() at all, so it cannot be masked by the behaviour under test.
	onDisk := readRecordFromDisk(t, root)
	if onDisk.Profiles["coder"] != rec.Profiles["coder"] ||
		onDisk.Origins[0] != rec.Origins[0] ||
		onDisk.Principal.Groups[0] != rec.Principal.Groups[0] {
		t.Errorf("the root-owned FILE changed after a caller mutated a returned record: %+v", onDisk)
	}
}

// The same property for Principal(), which hands out Groups without the record
// around it. Mutated directly, read back by a second call.
func TestPrincipalIsACopyDownToItsGroups(t *testing.T) {
	rec := testRecord(t)
	root := newRoot(t, rec)
	id := openOK(t, root, testExpectation(), agreeingIssuer(StatusValid))

	p := id.Principal()
	p.Groups[0] = "wheel"
	p.Name = "somebody-else"

	again := id.Principal()
	if again.Groups[0] != rec.Principal.Groups[0] {
		t.Errorf("Principal().Groups[0] is %q after a caller wrote to it, want %q",
			again.Groups[0], rec.Principal.Groups[0])
	}
	if again.Name != rec.Principal.Name {
		t.Errorf("Principal().Name is %q, want %q", again.Name, rec.Principal.Name)
	}
}

// The two returned records must not share their reference types WITH EACH
// OTHER either. A clone that returned one cached copy would pass the test
// above — the internal record would be untouched — while every caller in the
// process scribbled on one shared map.
func TestTwoRecordsShareNothing(t *testing.T) {
	root := newRoot(t, testRecord(t))
	id := openOK(t, root, testExpectation(), agreeingIssuer(StatusValid))

	a, b := id.Record(), id.Record()
	a.Profiles["coder"] = "a"
	a.Origins[0] = "a"
	a.Principal.Groups[0] = "a"
	if b.Profiles["coder"] == "a" || b.Origins[0] == "a" || b.Principal.Groups[0] == "a" {
		t.Error("two records returned by Record() share their map or slices with each other")
	}
}

// ⚠ nil and empty are DIFFERENT FACTS on a file that decides who may talk to
// this daemon, and a clone that turned one into the other would be editing the
// record it exists to protect.
func TestCloneKeepsNilNil(t *testing.T) {
	var r InstallRecord
	c := r.clone()
	if c.Profiles != nil {
		t.Errorf("a nil Profiles cloned to %v", c.Profiles)
	}
	if c.Origins != nil {
		t.Errorf("a nil Origins cloned to %v", c.Origins)
	}
	if c.Principal.Groups != nil {
		t.Errorf("a nil Groups cloned to %v", c.Principal.Groups)
	}

	empty := InstallRecord{Profiles: map[string]string{}, Origins: []string{}}
	ec := empty.clone()
	if ec.Profiles == nil || ec.Origins == nil {
		t.Error("an empty Profiles or Origins cloned to nil — an empty allow-list and an absent one are not the same claim")
	}
}

// The record loader REJECTS rather than defaults, on every arm. Each case is
// one edit away from a record that loads, so the case is the edit.
func TestLoadInstallRecordRejectsRatherThanDefaults(t *testing.T) {
	good := testRecord(t)

	for _, c := range []struct {
		name string
		edit func(r *InstallRecord)
		want error
	}{
		{"an unknown FUTURE schema", func(r *InstallRecord) { r.Schema = recordSchema + 1 }, ErrMalformedRecord},
		{"a superseded schema", func(r *InstallRecord) { r.Schema = recordSchema - 1 }, ErrMalformedRecord},
		{"the zero schema, which is what an absent field unmarshals to", func(r *InstallRecord) { r.Schema = 0 }, ErrMalformedRecord},
		{"no install_id — UUID{} names \"nobody issued this\"", func(r *InstallRecord) { r.InstallID = UUID{} }, ErrMalformedRecord},
		{"no principal.name", func(r *InstallRecord) { r.Principal.Name = "" }, ErrMalformedRecord},
		{"no principal.id", func(r *InstallRecord) { r.Principal.ID = "" }, ErrMalformedRecord},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := good
			rec.Principal = good.Principal.clone()
			c.edit(&rec)
			root := newRoot(t, rec)
			if _, err := loadInstallRecord(root); !errors.Is(err, c.want) {
				t.Fatalf("loadInstallRecord error = %v, want %v", err, c.want)
			}
		})
	}
}

// The arms that cannot be written through the typed fixture, because the type
// refuses to marshal them.
func TestLoadInstallRecordRejectsBytesThatAreNotARecord(t *testing.T) {
	for _, c := range []struct {
		name string
		body string
		want error
	}{
		{"empty file", "", ErrMalformedRecord},
		{"truncated json", `{"schema":2,"install_id":"`, ErrMalformedRecord},
		{"a json array", `[]`, ErrMalformedRecord},
		{"the authority spelled the way encoding/json would write a uint8", `{"schema":2,"principal":{"authority":1}}`, ErrMalformedRecord},
		{"an authority nobody has", `{"schema":2,"principal":{"authority":"ldap","name":"x","id":"1:1"}}`, ErrMalformedRecord},
		{"a title-cased authority", `{"schema":2,"principal":{"authority":"Local","name":"x","id":"1:1"}}`, ErrMalformedRecord},
		{"no principal at all", fmt.Sprintf(`{"schema":%d,"install_id":"00000000-0000-4000-8000-000000000001"}`, recordSchema), ErrMalformedRecord},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := newRootNoRecord(t)
			writeRawRecord(t, root, c.body)
			if _, err := loadInstallRecord(root); !errors.Is(err, c.want) {
				t.Fatalf("loadInstallRecord error = %v, want %v", err, c.want)
			}
		})
	}
}

// readRecordFromDisk is deliberately NOT loadInstallRecord: it shares no
// validation, no path helper and no clone with the code under test, so it
// cannot be masked by it.
func readRecordFromDisk(t *testing.T, root string) InstallRecord {
	t.Helper()
	b, err := os.ReadFile(installRecordPath(root))
	if err != nil {
		t.Fatalf("reading the record back: %v", err)
	}
	var r InstallRecord
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("decoding the record read back: %v", err)
	}
	return r
}
