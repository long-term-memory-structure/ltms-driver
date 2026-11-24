package perm

import "github.com/long-term-memory-structure/ltms-driver/internal/ident"

// kindMax is the Kind axis's width, and it is declared HERE rather than read
// from ident, because ident's own kindMax is unexported — deliberately, and
// with a comment saying so: "it is the size of an array this package authors,
// not a bound any caller should read or iterate to."
//
// ⚠ THIS IS A SECOND COPY OF A WIDTH, and a second copy can disagree with the
// first. If ident ever appends a fifth Kind AFTER KindSubagent, ident's width
// moves and this one does not, and every array below silently stops covering
// the new Kind — with every test in this package still green, because they all
// derive from THIS sentinel. Nothing in the Go type system catches it.
//
// ⟹ TestKindWidthTracksIdent parses ../ident/kind.go and counts the exported
// Kind constants declared there against this value. It is the only instrument
// that can see across the package boundary, and it is why this const is
// anchored on the last MEMBER rather than written as a digit.
const kindMax = ident.KindSubagent + 1

// Kinds, Roles and Grades publish the three closed domains, because a consumer
// must be able to enumerate them from OUTSIDE this package and the sentinels
// are unexported.
//
// ⚠ THEY ARE DERIVED FROM THE SENTINELS, NEVER RETURNED AS SLICE LITERALS, and
// that is a constraint a frozen sibling specification imposes rather than a
// style note. A hand-written `return []Role{RoleUnset, RoleOperator, …}`
// compiles, satisfies a length check today, and SILENTLY UNDER-FIRES the day a
// sixth Role is added: the consumer's sweep would cover five roles out of six
// and report PASS, and the consumer cannot detect that from outside this
// package. An authored list does not grow when this package does.
//
// They return the domain in DECLARATION ORDER INCLUDING the Unset sentinel,
// because the Unset cases are exactly the ones a consumer's exhaustive check
// must not silently skip.
//
// ⚠ A BOUND IS NOT EXPORTED INSTEAD. An exported RoleMax invites arithmetic on
// enum values, and no ordering is defined on these types. The loops below use
// this package's own indices, which is not the rule it appears to break: the
// prohibition forbids EXPORTING a bound so that other packages compare enum
// values, not the package that declares the block from walking it. The whole
// point of returning a slice is that the ordering stops at these functions.
func Kinds() []ident.Kind {
	out := make([]ident.Kind, 0, kindMax)
	for k := ident.KindUnset; k < kindMax; k++ {
		out = append(out, k)
	}
	return out
}

// Roles is the one of the three a frozen consumer names by hand. It replaces
// the `perm.AllRoles()` that consumer asked for: same type, same population,
// same declaration order, different name.
func Roles() []Role {
	out := make([]Role, 0, roleMax)
	for r := RoleUnset; r < roleMax; r++ {
		out = append(out, r)
	}
	return out
}

// Grades completes the trio.
func Grades() []Grade {
	out := make([]Grade, 0, gradeMax)
	for g := GradeUnset; g < gradeMax; g++ {
		out = append(out, g)
	}
	return out
}
