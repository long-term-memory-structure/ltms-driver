package perm

// Mode is the read/write axis of a path question. It is written out rather
// than left in a comment, which is what an earlier revision did with it.
//
// ⚠ ITS CONSUMER IS InScope, WHICH NOW EXISTS: `InScope(a Actor, path string,
// m Mode) error` is deliberately a different function from Can and it DOES
// read a path — path containment is not a grant decision, and that separation
// is the reason the grant invariant is stateable at all. The type was declared
// one round before its consumer because Scope's two lists are what InScope
// reads, and a Mode-shaped hole in the package would have been filled by a
// bool at the call site.
//
// ⚠ ModeUnset IS REFUSED BY InScope RATHER THAN DEFAULTED. A path question
// with no read/write axis is not answerable in either direction, and the safe
// direction is not "read": Scope.Read is the WIDER of an actor's two lists, so
// treating an unset mode as a read would silently widen every question that
// forgot to set one.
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
