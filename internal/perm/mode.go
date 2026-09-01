package perm

// Mode is the read/write axis of a path question. It is written out rather
// than left in a comment, which is what an earlier revision did with it.
//
// ⚠ ITS CONSUMER IS NOT IN THIS ACTIVATION. The specification declares
// `InScope(a Actor, path string, m Mode) error`, which is deliberately a
// different function from Can and which DOES read a path — path containment is
// not a grant decision, and that separation is the reason the grant invariant
// is stateable at all. InScope is not in this round's build list; the type is,
// because Scope's two lists are what it will read and a Mode-shaped hole in
// the package would be filled by a bool at the call site.
type Mode uint8

const (
	ModeUnset Mode = iota // zero value INVALID
	ModeRead
	ModeWrite

	// modeMax is the width, UNEXPORTED for the reason roleMax is.
	modeMax
)

// String is diagnostic only, for the reason Role.String is.
func (m Mode) String() string {
	switch m {
	case ModeUnset:
		return "ModeUnset"
	case ModeRead:
		return "ModeRead"
	case ModeWrite:
		return "ModeWrite"
	}
	return "Mode(?)"
}
