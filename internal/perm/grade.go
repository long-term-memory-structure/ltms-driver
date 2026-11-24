package perm

// Grade is the tool's side of the grade decision: what a tool IS, against
// which MayUse decides what an actor may be HANDED.
//
// ⛔ NO ORDERING IS DEFINED ON Grade. GradeResearch is not "more" than
// GradeTask; the two are different cells, and the table says so.
type Grade uint8

const (
	GradeUnset     Grade = iota // INVALID: MayUse is false for it. Registry.Add takes no Grade.
	GradeSubstrate              // USPCS only. NEVER grantable to a subagent, at any role.
	GradeTask                   // grantable to a subagent; executed inside its own Scope
	GradeResearch               // GradeTask, AND the actor's role must be RoleResearch

	// gradeMax is the table width, UNEXPORTED for the reason roleMax is.
	//
	// ★ THIS IS THE SENTINEL THE PROJECT GOT WRONG. A previous specification
	// revision asserted this axis as 5 in six places while the enum has four
	// members, and the anti-recurrence check it introduced hard-coded the same
	// digit — so the instrument certifying the fix went RED against correct
	// code. Nothing in this package may write that width as a digit again.
	gradeMax
)

// String is diagnostic only, for the reason Role.String is.
func (g Grade) String() string {
	switch g {
	case GradeUnset:
		return "GradeUnset"
	case GradeSubstrate:
		return "GradeSubstrate"
	case GradeTask:
		return "GradeTask"
	case GradeResearch:
		return "GradeResearch"
	}
	return "Grade(?)"
}
