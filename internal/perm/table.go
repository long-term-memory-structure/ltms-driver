package perm

import "github.com/long-term-memory-structure/ltms-driver/internal/ident"

// grants and mayUse TOGETHER are the entire permission model, as data, SIZED
// AT COMPILE TIME. Both are allow-lists: a right is selected INTO an actor's
// surface, never subtracted from a parent's. Neither is derived from the other
// and neither is derived from anything else.
//
// ⚠ THEIR SIZES ARE NOT WRITTEN HERE AS DIGITS, and that omission is the
// point. Each dimension is its enum's own sentinel, so the arrays cannot
// disagree with the enums they index — which is the defect this package is
// known for. The cell counts are kindMax·roleMax·capMax and
// kindMax·roleMax·gradeMax, and TestTheArraysHaveTheirEnumsDimensions asserts
// exactly that, in that form.
//
// ⚠ THE AUTHORED CELLS ARE THE `true` ONES, and they are written at named
// coordinates. Every `false` is the language's zero value. That is not a
// derivation: a cell is true because a human typed the two constants that
// address it, and no cell's value is a consequence of a constant's position.
// The false cells are covered by the unit tests all the same, which enumerate
// the ARRAYS against a separately-written expectation rather than against the
// arrays themselves.
//
// ⚠ THE PLANES NOBODY PRINTS ARE STILL PART OF THE ARRAY. The KindUnset plane,
// the RoleUnset plane and the GradeUnset row are entirely false, and they are
// authored false rather than merely unreachable — "unreachable" is a claim
// about today's call sites and `false` is a property of the data. The gap
// between a table a human draws (four columns) and an array a machine indexes
// (twenty planes) is the surface the historic defect travelled on.
//
// ⚠ WHY EVERY OPERATOR CELL IS FALSE, in both arrays, which is a position and
// not an oversight: the operator does not act THROUGH this harness's
// capability surface. It holds no tool, opens no Ctx and never appears in a
// registry. Its authority is exercised on the filesystem, where the substrate
// cannot reach. KindOperator exists so the system can SAY WHO ASKED, not so
// that it can grant.
var grants = [kindMax][roleMax][capMax]bool{
	ident.KindSubstrate: {
		RoleSubstrate: {
			CapMemoryWrite: true,
			CapHistoryRead: true,
			CapShell:       true,
			CapGit:         true,
			CapSpawn:       true,
			CapDesktop:     true,
			CapNet:         true,
		},
	},
	ident.KindSubagent: {
		// RoleGeneric holds nothing. A generic subagent gets tools, not
		// capabilities: its whole surface is what mayUse hands it.
		RoleResearch: {
			// The one capability any subagent holds, and the reason
			// RoleResearch exists: "No web search except for Research agents".
			CapNet: true,
		},
	},
}

// mayUse's storage. The grade decision had a signature and no array once, so a
// `== false` sweep over it read green BECAUSE THE MODEL WAS ABSENT: a total
// function over a finite domain backed by no array returns Go's zero value for
// every tuple, and the zero value of bool is the answer the sweep wanted.
// "The domain is a compile-time constant" is a claim about the SIGNATURE and
// says nothing about whether the DATA exists. This is the data.
var mayUse = [kindMax][roleMax][gradeMax]bool{
	ident.KindSubstrate: {
		RoleSubstrate: {
			GradeSubstrate: true,
			GradeTask:      true,
			GradeResearch:  true,
		},
	},
	ident.KindSubagent: {
		RoleGeneric: {
			GradeTask: true,
		},
		RoleResearch: {
			GradeTask:     true,
			GradeResearch: true,
		},
	},
}

// Can is the ONE capability decision in the system, and it is an array lookup.
//
// ★ Look at what the signature CANNOT take: no Actor, no struct, no string, no
// slice, no request body, no tool arguments, no prose. Its entire domain is
// tuples of closed enumerations. A TOTAL FUNCTION OVER A FINITE DOMAIN CANNOT
// READ ANYTHING ELSE — "dispositional decision making is outside the scope of
// this design" is then enforced by the type system rather than by anyone's
// restraint.
//
// Out-of-range arguments answer false rather than panicking. A permission
// question is answered NO when it cannot be answered, and a bounds check is
// the one comparison this package makes against an enum — against its
// SENTINEL, which is the width, never against another member, which would be
// a rank.
func Can(k ident.Kind, r Role, c Capability) bool {
	if k >= kindMax || r >= roleMax || c >= capMax {
		return false
	}
	return grants[k][r][c]
}

// MayUse is the ONE grade decision, and it is the SAME KIND OF THING: an array
// lookup over a closed domain, with its own authored array.
//
// SEMANTICS, stated because their absence was measured and handed over:
// MayUse(k, r, g) reports whether an actor of kind k at role r may be HANDED a
// tool carrying grade g. It is not a statement about the tool's effect, it is
// not transitive, and it is meant to be consulted exactly once per tool per
// registry build — though no registry build in this tree consults it:
// internal/tools' Tool carries no grade, and nothing outside this package's
// tests calls MayUse. A false cell means the tool is to be ABSENT from that
// actor's registry — not present-and-refused.
//
// Out-of-range arguments answer false, for the reason Can's do.
func MayUse(k ident.Kind, r Role, g Grade) bool {
	if k >= kindMax || r >= roleMax || g >= gradeMax {
		return false
	}
	return mayUse[k][r][g]
}
