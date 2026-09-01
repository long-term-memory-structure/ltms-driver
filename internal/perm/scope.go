package perm

import "fmt"

// Scope is an actor's PATH reach: what it may read, and what it may write.
//
// Two lists, because a subagent gets READ on knowledge stores and WRITE only
// in its own task folder — one root cannot express that.
//
// ⚠ BOUNDEDNESS IS AN EXPLICIT FIELD, not `read == nil`. An earlier encoding
// spelled "unbounded" as a nil read list, which was unambiguous while there
// were exactly two Kinds. With an operator there are THREE cases, and
// nil-versus-empty is the wrong instrument for a three-way distinction: the
// operator holds NO in-process reach at all, which is neither "everything" nor
// "these paths". The DECISION is unchanged — the substrate's read is unbounded
// and the OS ACL is its fence — only the encoding now says which of the three
// it is.
//
// ⟹ THE THREE SHAPES ARE TOTAL AND DISJOINT, and each pairs with exactly one
// Kind:
//
//	unbounded                     → UnboundedScope() → KindSubstrate ONLY
//	bounded, no read paths        → NoScope()        → KindOperator  ONLY
//	bounded, ≥1 read path         → NewScope(…)      → KindSubagent  ONLY
//
// ⚠ The second and third are separated by NewScope REFUSING an empty read
// list, and that refusal is load-bearing rather than tidy: without it,
// NewScope(nil, nil) is byte-identical to NoScope(), and NewActor would have
// to answer two different rules over one value.
//
// ★ The fields are unexported, so the only composite literal a foreign package
// can write is Scope{} — which is exactly NoScope(), the LEAST privileged of
// the three, legal only for the Kind whose every grant cell is false. The zero
// value is safe by construction rather than by a check.
type Scope struct {
	unbounded bool
	read      []string
	write     []string
}

// NewScope builds a BOUNDED scope and validates write ⊆ read.
//
// ⚠ THE SUBSET IS SET INCLUSION OVER THE PATHS AS GIVEN, not path containment:
// a write path must appear in the read list, not merely sit beneath one of its
// entries. Path containment is a different question, it needs path semantics,
// and those live in InScope — which is deliberately a different function
// because path containment is not a grant decision. Set inclusion is the
// fail-closed reading of the two: it refuses pairs that containment would
// admit, never the reverse.
//
// The slices are CLONED. A caller that keeps its slice and appends to it later
// must not be able to widen an actor that has already been constructed.
func NewScope(read, write []string) (Scope, error) {
	if len(read) == 0 {
		return Scope{}, fmt.Errorf("%w: NewScope builds the bounded shape; NoScope() is the empty one", ErrEmptyScope)
	}
	in := make(map[string]struct{}, len(read))
	for _, p := range read {
		in[p] = struct{}{}
	}
	for _, w := range write {
		if _, ok := in[w]; !ok {
			return Scope{}, fmt.Errorf("%w: %q is writable but not readable", ErrWriteNotInRead, w)
		}
	}
	return Scope{read: clone(read), write: clone(write)}, nil
}

// UnboundedScope is the SUBSTRATE'S ONLY scope: the read reach is not
// enumerated here because the OS ACL is the fence, and a path list inside this
// process would be a fence enforced inside a process that grants its principal
// a shell.
func UnboundedScope() Scope { return Scope{unbounded: true} }

// NoScope is the OPERATOR'S ONLY scope: no in-process reach whatever. The
// operator's authority is exercised on the filesystem, outside this process.
func NoScope() Scope { return Scope{} }

// Unbounded distinguishes UnboundedScope from the other two shapes. It is what
// makes "unbounded read only for the substrate" checkable in both directions,
// and it is the reason the boundedness flag is a field rather than an encoding.
func (s Scope) Unbounded() bool { return s.unbounded }

// Read returns a COPY of the read list. A caller that could mutate the
// returned slice could widen a scope that a constructor already validated.
func (s Scope) Read() []string { return clone(s.read) }

// Write returns a COPY of the write list, for the reason Read does.
func (s Scope) Write() []string { return clone(s.write) }

// isNone reports the operator's shape: bounded, and with nothing in it. It is
// unexported because it is a fact NewActor needs and no consumer does — a
// consumer asking "is this NoScope" is asking a rights question, and rights
// questions are Can and MayUse.
func (s Scope) isNone() bool { return !s.unbounded && len(s.read) == 0 }

// clone copies a path list, returning nil for an empty one so that a cloned
// Scope compares equal to the constructor's own output under reflect.DeepEqual.
func clone(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}
