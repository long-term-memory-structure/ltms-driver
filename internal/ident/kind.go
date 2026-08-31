package ident

// Kind is the actor class. There are FOUR values and three real ones.
//
// ⛔ NO ORDERING IS DEFINED ON Kind. The numeric values are ARRAY INDICES and
// are never compared with < or >. Every right is a cell in an authored table,
// never a consequence of a constant's position. A rights check that reads
// `k > KindSubagent` is a rights table nobody wrote, and it would silently
// re-rank the moment a fifth constant is inserted anywhere but the end.
type Kind uint8

const (
	KindUnset Kind = iota // zero value is INVALID; constructors reject it

	// KindOperator is the party that owns the install and pays the invoice.
	// NOT issued by the substrate and NOT in-process: it arrives over a
	// transport, and is recognised there and nowhere else.
	KindOperator

	// KindSubstrate is the USPCS. Exactly one live per install root.
	KindSubstrate

	// KindSubagent is ephemeral; issued by the substrate; expires with its
	// window.
	KindSubagent

	// kindMax is the table width. It is UNEXPORTED on purpose: it is the size
	// of an array this package authors, not a bound any caller should read or
	// iterate to. A population is derived from it here, never authored there.
	kindMax
)
