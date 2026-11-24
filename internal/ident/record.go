package ident

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// recordSchema is the install record's schema number, written down ONCE. The
// spec gives it as 2; every other mention of that width — the validation
// below, and the test that pins it — derives from this constant rather than
// restating the digit, because a value written down twice can disagree with
// itself.
// RecordSchema is EXPORTED because the record now has two parties: the
// elevated installer WRITES this field and loadInstallRecord READS it. A `2`
// typed into the installer would be the same defect the Go-command decision
// removed one field over — a second content-bearing definition of an on-disk
// fact, in the one place where disagreement means "this binary reads schema 2"
// against a file that says something else.
const RecordSchema = 2

// recordSchema is this package's own spelling. It is an ALIAS and not a second
// definition: one value, one pointer. It is kept rather than renamed because
// prohibitions_test.go's forbidden-identifier list names it and checks that
// list against declaredInPackage — a rename would turn that arm into a search
// for a symbol that does not exist.
const recordSchema = RecordSchema

// InstallRecord is identity/install.json, typed.
//
// ★ IT IS ROOT-OWNED AND THE SUBSTRATE CANNOT WRITE IT. That is the whole
// reason this type exists as a separate thing from Expectation: the two carry
// overlapping facts from FILES WITH DIFFERENT OWNERS, so they can disagree,
// and where they do THE ROOT-OWNED RECORD WINS — a fatal start error, never a
// merge and never a default.
//
// The json tags are written out because a field name is a fact about Go and a
// JSON key is a fact about an on-disk record two other parties read.
//
// ⚠ THREE OF ITS FIELDS ARE REFERENCE TYPES, not two: Profiles, Origins, and
// Principal.Groups one level down. Record() hands this struct to callers, so
// every one of the three has to be cloned or the caller is holding a handle
// into the root-owned record. See clone, and TestRecordIsADeepCopy.
type InstallRecord struct {
	InstallID     UUID              `json:"install_id"`
	IssuedAt      time.Time         `json:"issued_at"`
	IssuedBy      string            `json:"issued_by"` // "installer@<host>"
	Root          string            `json:"root"`
	Schema        int               `json:"schema"` // recordSchema
	Principal     Principal         `json:"principal"`
	OperatorGroup string            `json:"operator_group"`     // the OS group whose members are KindOperator
	AdoptedHead   string            `json:"adopted_store_head"` // dag hash, or ""
	Profiles      map[string]string `json:"profiles"`           // spawn profile name -> role name
	Origins       []string          `json:"origins"`            // the CLOSED CORS allow-list
}

// clone is the DEEP COPY behind Identity.Record().
//
// ⚠ A shallow copy here is not a smaller version of this function, it is the
// absence of it: the struct copy Go gives for free duplicates the map HEADER
// and the slice HEADER, so a caller that writes r.Origins[0] or
// r.Profiles["x"] writes THE ROOT-OWNED RECORD, through a value it was handed
// precisely so it could not.
//
// The origin allow-list is the case that makes this load-bearing rather than
// hygienic: internal/server reads Record().Origins and nothing else reads it,
// and "a set the substrate can widen is a set the substrate issued" is the
// defect that put that list in a root-owned file in the first place.
//
// nil is preserved as nil in both cases. An absent list and an empty list are
// different facts on a file that decides who may talk to this daemon, and a
// clone that turned one into the other would be editing the record.
func (r InstallRecord) clone() InstallRecord {
	out := r
	if r.Profiles != nil {
		out.Profiles = make(map[string]string, len(r.Profiles))
		for k, v := range r.Profiles {
			out.Profiles[k] = v
		}
	}
	if r.Origins != nil {
		// ⚠ NOT append([]string(nil), …): appending nothing to a nil slice
		// yields nil, so an EMPTY origin allow-list would clone to an ABSENT
		// one. Caught by TestCloneKeepsNilNil, which is why it is written.
		out.Origins = make([]string, len(r.Origins))
		copy(out.Origins, r.Origins)
	}
	out.Principal = r.Principal.clone()
	return out
}

// clone deep-copies the one reference type on Principal. It is separate from
// InstallRecord.clone because Identity.Principal() hands out a Principal
// without the record around it, and Groups is a handle into the root-owned
// record either way.
func (p Principal) clone() Principal {
	out := p
	if p.Groups != nil {
		// Same reason as Origins: empty is not absent.
		out.Groups = make([]string, len(p.Groups))
		copy(out.Groups, p.Groups)
	}
	return out
}

// installRecordPath is this package's spelling of identity/install.json.
// It DELEGATES: the location moved to layout.go and became exported when the
// installer arrived, because that file now has a writer as well as a reader.
func installRecordPath(root string) string { return InstallRecordPath(root) }

// loadInstallRecord reads and VALIDATES the root-owned record.
//
// ⛔ IT NEVER CREATES ONE. A missing record is a fatal start error naming the
// installer, not a cue to mint an identity: an identity that is issued moves
// accountability to a party with exposure, and an identity this process minted
// for itself has nobody behind it but this process.
//
// Every rejection below is a NAMED PATH and none of them is a default. A
// record that is absent, truncated, of an unknown schema, or missing the
// values the ownership predicate compares with == must fail to load rather
// than produce an Identity that reads as complete.
func loadInstallRecord(root string) (InstallRecord, error) {
	path := installRecordPath(root)
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return InstallRecord{}, fmt.Errorf(
				"%w: %s does not exist. This identity is ISSUED BY THE ELEVATED INSTALLER "+
					"(cmd/driver-install) and by nothing else; the substrate does not mint one for itself",
				ErrNoInstallRecord, path)
		}
		return InstallRecord{}, fmt.Errorf("%w: reading %s: %v", ErrMalformedRecord, path, err)
	}

	var r InstallRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return InstallRecord{}, fmt.Errorf("%w: parsing %s: %v", ErrMalformedRecord, path, err)
	}

	switch {
	case r.Schema != recordSchema:
		return InstallRecord{}, fmt.Errorf(
			"%w: %s declares schema %d, and this binary reads schema %d. An unknown schema is an "+
				"error, never a best effort", ErrMalformedRecord, path, r.Schema, recordSchema)
	case r.InstallID.IsZero():
		return InstallRecord{}, fmt.Errorf(
			"%w: %s carries no install_id. UUID{} is the one invalid value and it names "+
				"\"nobody issued this\"", ErrMalformedRecord, path)
	case r.Principal.Authority == AuthorityUnset || r.Principal.Authority >= authorityMax:
		return InstallRecord{}, fmt.Errorf(
			"%w: %s carries no usable principal.authority", ErrMalformedRecord, path)
	case r.Principal.Name == "":
		return InstallRecord{}, fmt.Errorf(
			"%w: %s carries no principal.name, so there is nothing for driver.json's "+
				"identity.principal_name to be checked against", ErrMalformedRecord, path)
	case r.Principal.ID == "":
		return InstallRecord{}, fmt.Errorf(
			"%w: %s carries no principal.id, and the uid comparison in server's unix branch "+
				"is that field", ErrMalformedRecord, path)
	}
	return r, nil
}
