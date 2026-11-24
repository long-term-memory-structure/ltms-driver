// Package perm is the permission model: who may do what, as data.
//
// Four properties are load-bearing rather than stylistic, and each one is a
// decision recorded elsewhere that this package is the implementation of:
//
//   - IT IMPORTS ident AND NOTHING ELSE OF OURS. The dependency runs one way,
//     perm → ident, and never the reverse: the rings are drawn around the
//     identity, so the centre must not learn what a ring is.
//
//   - EVERY RIGHT IS A CELL IN AN AUTHORED TABLE, never a consequence of a
//     constant's position. NO ORDERING IS DEFINED ON Kind, Role or Grade. A
//     rights check that reads `k > KindSubagent` is a rights table nobody
//     wrote, and it re-ranks silently the moment a constant is inserted
//     anywhere but the end. TestNoOrderingOnTheEnums is the fence.
//
//   - A GRANT DECISION CANNOT READ THE REQUEST. Can and MayUse take no Actor,
//     no struct, no string, no slice and no request body. Their whole domain is
//     tuples of closed enumerations, so a total function over a finite domain
//     cannot read anything else — the requirement that "dispositional decision
//     making is outside the scope of this design" is enforced by the type
//     system rather than by anyone's restraint. TestGrantDecisionsCannotRead
//     TheRequest is the fence.
//
//   - THE WIDTHS ARE DERIVED, NEVER RESTATED. kindMax, roleMax, gradeMax,
//     capMax, modeMax and rootKindMax are the sentinels, they are UNEXPORTED,
//     they are counted by NAME rather than as a digit, and no test or
//     assertion in this package writes a width as a literal digit. This is not
//     style: a previous revision of the specification wrote the grade width as
//     the digit 5 in six places against a four-member enum, and the check
//     introduced to prevent recurrence hard-coded the same wrong digit, so it
//     went RED against a correct implementation. A width written down twice can
//     disagree with itself; a width derived cannot.
//
//   - THE GRANT HALF AND THE PATH HALF ARE TWO FUNCTIONS, NOT ONE. Can answers
//     WHETHER an actor may do a thing at all; InScope answers WHERE it may do
//     it. Keeping them disjoint is what makes the property above STATEABLE: a
//     grant decision cannot read the request precisely because the function
//     that reads a path is a different one. Nothing reachable from InScope
//     names Can, MayUse, grants, mayUse or any Cap* constant, and that is
//     fenced twice — structurally by TestInScopeDoesNotConsultTheGrantTable
//     and behaviourally by TestZeroingTheGrantTablesDoesNotChangeInScope.
//
// ⚠ THIS PACKAGE IS THE DECISION AND NOT ITS ENFORCEMENT. Can and MayUse
// answer; nothing here calls them. InScope answers, and nothing here calls it
// either — the caller it was written for is internal/tools' Ctx.resolve, which
// today does its own path containment without consulting this package, and
// nothing outside the tests calls InScope at all. Moving that decision is a
// seam's work and not this package's.
//
// ⚠ MemoryRoots() IS EMPTY UNTIL cmd/driverd CALLS RegisterMemoryRoot AT BOOT,
// and an empty root set means InScope's memory-write arm refuses nothing. A
// consumer that loops over the roots is looping over nothing and reads green
// while checking nothing — which is why the identity design's substrate-only
// rule requires its test to FAIL when len(MemoryRoots()) == 0 rather than skip.
package perm

import "errors"

// The package's named errors. Every one of them is a PATH: a caller that gets
// one knows which door it came from and can branch on it with errors.Is. They
// are named rather than left as formatted strings because a test that asserts
// on an error's text is a test of the message, not of the behaviour.
//
// All six come out of the two validating constructors, NewActor and NewScope,
// which are the only functions in this package that can fail. Can and MayUse
// cannot fail: they are total.
var (
	// ErrInvalidKind is returned for KindUnset and for any Kind outside the
	// table. The zero value names "nobody said" and is never "the usual one".
	ErrInvalidKind = errors.New("perm: invalid actor kind")

	// ErrInvalidRole is the same refusal on the role axis.
	ErrInvalidRole = errors.New("perm: invalid role")

	// ErrKindRoleMismatch is a legal Kind and a legal Role that do not pair.
	// Twenty pairs exist and exactly six are legal; this is the other fourteen.
	ErrKindRoleMismatch = errors.New("perm: kind and role do not pair")

	// ErrScopeKindMismatch is a scope of the wrong SHAPE for the kind:
	// UnboundedScope for anything but the substrate, NoScope for anything but
	// the operator, a bounded scope for anything but a subagent.
	ErrScopeKindMismatch = errors.New("perm: scope shape does not pair with this kind")

	// ErrWriteNotInRead is NewScope's subset refusal: a write path that is not
	// also a read path. Write reach is never wider than read reach.
	ErrWriteNotInRead = errors.New("perm: write path is not in the read set")

	// ErrEmptyScope is NewScope's refusal of a bounded scope with no read
	// paths. Such a value would be byte-identical to NoScope(), which is the
	// operator's and is refused for every other kind — two different rules
	// answering over one value is a rule that cannot be checked.
	ErrEmptyScope = errors.New("perm: a bounded scope needs at least one read path")
)
