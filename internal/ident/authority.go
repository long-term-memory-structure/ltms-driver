package ident

import "fmt"

// AuthorityKind names which authority issued a Principal.
type AuthorityKind uint8

const (
	AuthorityUnset AuthorityKind = iota // zero value INVALID; Open rejects it
	AuthorityLocal                      // the local OS account database: /etc/passwd, the SAM, DSLocal
	AuthorityAD                         // Active Directory, or a directory that answers like one
	authorityMax
)

// authorityText is the ON-DISK spelling, and it is the whole reason this type
// has a codec at all.
//
// identity/install.json's form is `"authority":"local"` — a STRING — and this
// type is a uint8. Without MarshalText/UnmarshalText, encoding/json refuses the
// string ("cannot unmarshal string into Go value of type ident.AuthorityKind")
// and writes the integer 1 back, so the documented install.json could neither
// be read nor written by the declared types. UUID, the other named type
// crossing this same file, declares exactly this pair for exactly this reason:
// install.json is world-readable for admin enumeration, and an admin
// enumerating installs must see "local" and "ad", not 1 and 2.
//
// The two spellings are EXACTLY the two an issuer selector accepts, which is
// what makes the root-owned Authority and the operator-owned Selector a
// comparison of like with like rather than a mapping someone has to remember.
//
// AuthorityUnset's slot is deliberately the empty string and is never reached:
// both directions of the codec skip index 0.
var authorityText = [authorityMax]string{
	AuthorityLocal: "local",
	AuthorityAD:    "ad",
}

// MarshalText writes "local" or "ad".
//
// AuthorityUnset and any out-of-range value are an ERROR, not "unset" and not
// "". A record whose authority nobody set must fail to write rather than
// produce a file that reads as complete — that file is world-readable and two
// other parties act on it.
func (a AuthorityKind) MarshalText() ([]byte, error) {
	if a == AuthorityUnset || a >= authorityMax {
		return nil, fmt.Errorf("%w: AuthorityKind(%d) has no on-disk form", ErrUnknownAuthority, uint8(a))
	}
	return []byte(authorityText[a]), nil
}

// UnmarshalText reads them back. EXACT and lower-case: "Local", "AD", "",
// "unset", " local" and every other near miss is an ERROR, never a default.
// A default here would let a mistyped install.json start the substrate under
// an authority nobody chose.
func (a *AuthorityKind) UnmarshalText(b []byte) error {
	s := string(b)
	for k := AuthorityUnset + 1; k < authorityMax; k++ {
		if authorityText[k] == s {
			*a = k
			return nil
		}
	}
	return fmt.Errorf("%w: %q is neither %q nor %q", ErrUnknownAuthority, s, authorityText[AuthorityLocal], authorityText[AuthorityAD])
}

// Principal is the AUTHORITY'S record of an account, MIRRORED. It describes
// the operator's account just as well as the substrate's — one type, three
// Kinds of holder.
//
// ⛔ IT HAS NO Role FIELD AND MUST NOT ACQUIRE ONE. A role is a fact about
// this system's relation to an account, not about the account. Writing it onto
// a struct that mirrors an ISSUED record would put a value we author inside an
// object whose whole value is that we did not author it — and it would publish
// it in world-readable install.json as though the authority had asserted it.
// The role discriminator lives on the actor type, which is a thing this system
// constructs and is therefore entitled to describe.
//
// ★ The absence is load-bearing on a second specification: the UI's wire types
// mirror it deliberately, so a Role added here silently invalidates that set.
// See TestPrincipalHasNoRoleField, which is the fence for it.
//
// The json tags are written out because a field name is a fact about Go and a
// JSON key is a fact about an on-disk record two other parties read.
type Principal struct {
	Authority AuthorityKind `json:"authority"` // "local" | "ad" on disk, via the codec above
	Name      string        `json:"name"`      // "driver-uspcs" | "DOMAIN\\svc-uspcs" | "alice"
	ID        string        `json:"id"`        // POSIX: "uid:gid"  |  Windows/AD: SID
	GUID      string        `json:"guid"`      // AD objectGUID; EMPTY on the local track
	Groups    []string      `json:"groups"`    // the policy handles — opaque to us, meaningful to the authority
}
