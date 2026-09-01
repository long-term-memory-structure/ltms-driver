package perm

// Role is a CLOSED ENUMERATION, not a string. It was `type Role string` once,
// threaded from a spawn call to a subagent constructor with nothing naming its
// source, while the only caller in the tree unmarshalled the model's own JSON.
// A string arriving from a model is not a role; it is a request for one.
//
// ⛔ NO ORDERING IS DEFINED ON Role. The numeric values are ARRAY INDICES.
//
// RoleOperator exists so that Can's domain stays a product of closed
// enumerations with no hole in it: an actor whose Kind is KindOperator must
// have SOME role, and giving it RoleSubstrate would make the two
// indistinguishable in the one table that decides everything.
type Role uint8

const (
	RoleUnset     Role = iota // zero value is INVALID; NewActor rejects it
	RoleOperator              // pairs with KindOperator, and with nothing else
	RoleSubstrate             // pairs with KindSubstrate, and with nothing else
	RoleGeneric               // coder, architect, adversarial — one grant
	RoleResearch              // the ONLY role that gets the network

	// roleMax is the table width. It is UNEXPORTED on purpose: an exported
	// RoleMax invites arithmetic on enum values, and no ordering is defined on
	// this type. A population is derived from it here — see Roles() — never
	// authored by a consumer.
	roleMax
)

// String is diagnostic only. It exists so a failing test names the constant
// instead of printing an index a reader has to count out, and it is NOT a
// codec: there is no ParseRole here, and a name has never been the way a Role
// enters this package.
func (r Role) String() string {
	switch r {
	case RoleUnset:
		return "RoleUnset"
	case RoleOperator:
		return "RoleOperator"
	case RoleSubstrate:
		return "RoleSubstrate"
	case RoleGeneric:
		return "RoleGeneric"
	case RoleResearch:
		return "RoleResearch"
	}
	return "Role(?)"
}
