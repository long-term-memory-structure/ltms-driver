package perm

import (
	"fmt"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// Actor is a party this system constructs in order to describe it. It is NOT
// the authority's record of an account — that is ident.Principal, which
// deliberately has no Role field, because a role is a fact about this system's
// relation to an account and not about the account.
//
// ⛔ EVERY FIELD IS UNEXPORTED AND THERE IS EXACTLY ONE DOOR. An actor with an
// illegal scope, or with a Kind and Role that do not pair, is not merely
// untested: it is UNCONSTRUCTIBLE. No composite literal from another package
// can produce one, because no composite literal from another package can set a
// field. TestActorHasNoExportedFields and TestNewActorIsTheOnlyDoor are the
// fences.
type Actor struct {
	kind    ident.Kind
	install ident.UUID
	id      string
	role    Role
	scope   Scope
}

// NewActor is the single validating door, and it enforces two rules.
//
// ★ ONE — THE KIND↔ROLE PAIRING, which is what makes the operator/substrate
// distinction checkable rather than conventional. Four Kinds × five Roles is
// twenty pairs; exactly SIX are legal:
//
//	KindOperator  ⟺ RoleOperator                      (1)
//	KindSubstrate ⟺ RoleSubstrate                     (1)
//	KindSubagent  ⟹ RoleGeneric | RoleResearch        (2)
//	and the two Unset values are rejected on both axes (the remaining 16 error)
//
// A pairing table is a table an instrument can enumerate; a pairing left to a
// comment is a convention, and the distinction is worth nothing as one.
//
// ★ TWO — THE SCOPE SHAPE, which pairs with the Kind just as tightly:
// UnboundedScope is the substrate's and no one else's, NoScope is the
// operator's and no one else's, and a bounded scope is a subagent's.
//
// ⚠ WHAT IT DOES NOT VALIDATE, deliberately and on the record: `install` and
// `id` pass through untouched. Neither specification states a rule for them —
// NewActor's stated duties are the two above — and the two construction sites
// the specification writes out verbatim supply values this constructor has no
// way to check. A constructor that rejected more than it was asked to would
// break a caller a frozen document already fixed. TestNewActorDoesNotValidate
// InstallOrID pins that as a decision rather than leaving it as a discovery.
func NewActor(kind ident.Kind, install ident.UUID, id string, role Role, sc Scope) (Actor, error) {
	if kind == ident.KindUnset || kind >= kindMax {
		return Actor{}, fmt.Errorf("%w: Kind(%d)", ErrInvalidKind, uint8(kind))
	}
	if role == RoleUnset || role >= roleMax {
		return Actor{}, fmt.Errorf("%w: %v", ErrInvalidRole, role)
	}

	// The pairing, written as the table it is. Each arm also states the scope
	// shape that Kind requires, because the two rules are one fact about a
	// party and splitting them across two switches invites them to drift.
	switch kind {
	case ident.KindOperator:
		if role != RoleOperator {
			return Actor{}, fmt.Errorf("%w: KindOperator pairs with RoleOperator and nothing else, got %v", ErrKindRoleMismatch, role)
		}
		if !sc.isNone() {
			return Actor{}, fmt.Errorf("%w: KindOperator holds NoScope() — no in-process reach", ErrScopeKindMismatch)
		}
	case ident.KindSubstrate:
		if role != RoleSubstrate {
			return Actor{}, fmt.Errorf("%w: KindSubstrate pairs with RoleSubstrate and nothing else, got %v", ErrKindRoleMismatch, role)
		}
		if !sc.Unbounded() {
			return Actor{}, fmt.Errorf("%w: KindSubstrate holds UnboundedScope() — the OS ACL is its fence", ErrScopeKindMismatch)
		}
	case ident.KindSubagent:
		if role != RoleGeneric && role != RoleResearch {
			return Actor{}, fmt.Errorf("%w: KindSubagent pairs with RoleGeneric or RoleResearch, got %v", ErrKindRoleMismatch, role)
		}
		if sc.Unbounded() || sc.isNone() {
			return Actor{}, fmt.Errorf("%w: KindSubagent holds a BOUNDED scope from NewScope()", ErrScopeKindMismatch)
		}
	default:
		// Unreachable while the Kind range check above holds, and written out
		// anyway: a fifth Kind added to ident lands HERE, as an error, rather
		// than falling past the switch into a constructed actor with no rule.
		return Actor{}, fmt.Errorf("%w: Kind(%d) has no pairing rule", ErrKindRoleMismatch, uint8(kind))
	}

	return Actor{
		kind:    kind,
		install: install,
		id:      id,
		role:    role,
		scope: Scope{
			unbounded: sc.unbounded,
			read:      clone(sc.read),
			write:     clone(sc.write),
		},
	}, nil
}

// Kind names the PARTY. This is what a spend-accounting consumer branches on,
// and it is the whole reason KindOperator exists: so that the system can say
// who asked.
func (a Actor) Kind() ident.Kind { return a.kind }

// Install is the install this actor is scoped to. An id is unique within an
// install and not across installs, so the pair is the identifier.
func (a Actor) Install() ident.UUID { return a.install }

// ID is stable, opaque, and comparable with ==. A spend-accounting consumer
// keys money on it.
//
// ⚠ Its precision is not uniform across parties, and that asymmetry is a
// finding rather than a detail: the substrate's id is issued by the OS
// authority and verified against the install record, while a caller arriving
// with a shared group credential is identified only by the credential class it
// presented. Attribution is exact for the party that spends and deliberately
// coarse for the party that only asks.
func (a Actor) ID() string { return a.id }

// Role is this system's description of the actor's function. It indexes the
// rights tables and it is not a rank.
func (a Actor) Role() Role { return a.role }

// Scope returns a COPY, with the path slices cloned. An actor whose scope a
// caller could mutate after construction is an actor whose scope was never
// validated.
func (a Actor) Scope() Scope {
	return Scope{
		unbounded: a.scope.unbounded,
		read:      clone(a.scope.read),
		write:     clone(a.scope.write),
	}
}
