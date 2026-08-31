package ident

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// UUID is an RFC 9562 UUID. It is a FIXED-SIZE ARRAY and not a string, for
// three reasons that are each load-bearing:
//
//  1. it is comparable with == and usable as a map key, which spend
//     attribution (map[UUID]float64) and the ownership predicate both require;
//  2. it has exactly ONE invalid value, the zero value, which Open rejects —
//     the same discipline as KindUnset and AuthorityUnset. A string type
//     admits "", "ATTACKER" and every other text that never passed a parse;
//  3. its width is not a policy question. A string's is.
//
// The text codec exists because identity/install.json is world-readable for
// admin enumeration and must carry the TEXT form.
type UUID [16]byte

// NewUUID mints a version-4 UUID from crypto/rand.
//
// The version and variant bits mean a minted UUID can never be UUID{}: byte 6
// always carries 0x40 and byte 8 always carries 0x80. The invalid zero value
// is therefore unreachable by minting, which is why IsZero can be trusted as
// the "nobody issued this" test rather than as a probability argument.
func NewUUID() (UUID, error) {
	var u UUID
	if _, err := rand.Read(u[:]); err != nil {
		return UUID{}, fmt.Errorf("ident: minting UUID: %w", err)
	}
	u[6] = (u[6] & 0x0f) | 0x40 // version 4
	u[8] = (u[8] & 0x3f) | 0x80 // the RFC 9562 variant
	return u, nil
}

// uuidByteAt gives, for each of the sixteen bytes, the offset in the canonical
// 36-character form at which its two hex digits begin. Written out rather than
// computed so the 8-4-4-4-12 grouping is one table a reader can check against
// the format, instead of arithmetic they have to trust.
var uuidByteAt = [16]int{0, 2, 4, 6, 9, 11, 14, 16, 19, 21, 24, 26, 28, 30, 32, 34}

// ParseUUID reads the canonical 8-4-4-4-12 form in lower-case hex and NOTHING
// ELSE. Upper-case hex, the Microsoft brace form {…}, the urn:uuid: prefix and
// the unhyphenated 32-character form are all refused.
//
// ⚠ encoding/hex would accept upper-case, so the digits are decoded here by
// hand. Widening the parse is not a convenience: it is a second spelling of an
// identifier the ownership predicate compares with ==.
//
// The parse is SYNTACTIC. The all-zero text parses to UUID{} and returns no
// error; UUID{} is rejected by IsZero at the sites that care, not here, so
// that the codec pair round-trips over every value of the type.
func ParseUUID(s string) (UUID, error) {
	if len(s) != 36 {
		return UUID{}, fmt.Errorf("%w: length %d, want 36: %q", ErrMalformedUUID, len(s), s)
	}
	if s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return UUID{}, fmt.Errorf("%w: hyphens must fall at 8-4-4-4-12: %q", ErrMalformedUUID, s)
	}
	var u UUID
	for i, at := range uuidByteAt {
		hi, ok := lowerHexNibble(s[at])
		if !ok {
			return UUID{}, fmt.Errorf("%w: %q at offset %d is not lower-case hex: %q", ErrMalformedUUID, s[at], at, s)
		}
		lo, ok := lowerHexNibble(s[at+1])
		if !ok {
			return UUID{}, fmt.Errorf("%w: %q at offset %d is not lower-case hex: %q", ErrMalformedUUID, s[at+1], at+1, s)
		}
		u[i] = hi<<4 | lo
	}
	return u, nil
}

func lowerHexNibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	}
	return 0, false
}

// String is the canonical 8-4-4-4-12 form, lower-case.
func (u UUID) String() string {
	var b [36]byte
	hex.Encode(b[0:8], u[0:4])
	b[8] = '-'
	hex.Encode(b[9:13], u[4:6])
	b[13] = '-'
	hex.Encode(b[14:18], u[6:8])
	b[18] = '-'
	hex.Encode(b[19:23], u[8:10])
	b[23] = '-'
	hex.Encode(b[24:36], u[10:16])
	return string(b[:])
}

// Short is the FIRST 8 HEX CHARACTERS of the canonical form — this is the
// definition every "<install-uuid-first-8>" in this system refers to, and it
// lives here so there is one of it.
func (u UUID) Short() string { return u.String()[:8] }

// IsZero reports the one invalid value. Open rejects it; NewUUID cannot
// produce it.
func (u UUID) IsZero() bool { return u == UUID{} }

// MarshalText writes the canonical text form. install.json carries it because
// that file is world-readable for admin enumeration.
func (u UUID) MarshalText() ([]byte, error) { return []byte(u.String()), nil }

// UnmarshalText reads it back through ParseUUID, so the file and the
// command line are held to exactly one grammar.
func (u *UUID) UnmarshalText(b []byte) error {
	parsed, err := ParseUUID(string(b))
	if err != nil {
		return err
	}
	*u = parsed
	return nil
}
