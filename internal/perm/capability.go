package perm

// Capability is what an actor may DO, against which Can decides.
//
// ⚠ IT HAS NO CapUnset, AND IT IS THE ONLY ONE OF THE FOUR ENUMS THAT DOES
// NOT. Kind, Role and Grade each carry an invalid zero value because each is a
// value some caller supplies and might fail to set. A Capability is never
// supplied by a caller and never unmarshalled: every use of it in this system
// is a constant written at a call site. There is nothing for an "unset"
// capability to mean.
//
// ★ That asymmetry is why a reader re-deriving these widths by eye gets them
// wrong, which is what happened: three enums have a zero member and this one
// does not, so the count is not the same arithmetic four times.
//
// ⛔ NO ORDERING IS DEFINED ON Capability either. CapNet is not "above"
// CapShell; they are two columns.
type Capability uint16

const (
	CapMemoryWrite Capability = iota // WHERE the memory lives is the memory design's; the predicate is ours
	CapHistoryRead                   // operating data and memory history
	CapShell
	CapGit
	CapSpawn
	CapDesktop // vscode, notifications
	CapNet     // "No web search except for Research agents"

	// capMax is the table width, UNEXPORTED for the reason roleMax is.
	capMax
)

// String is diagnostic only, for the reason Role.String is.
func (c Capability) String() string {
	switch c {
	case CapMemoryWrite:
		return "CapMemoryWrite"
	case CapHistoryRead:
		return "CapHistoryRead"
	case CapShell:
		return "CapShell"
	case CapGit:
		return "CapGit"
	case CapSpawn:
		return "CapSpawn"
	case CapDesktop:
		return "CapDesktop"
	case CapNet:
		return "CapNet"
	}
	return "Capability(?)"
}
