package usersys

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

var AccountName = scheme.UserSystemAccountName

type Portal scheme.UserSystemPortal

func (p Portal) Validate() error {
	return scheme.UserSystemPortal(p).Validate()
}

// Restrict preserves the old credential path on instances without portal policy.
func (p Portal) Restrict(f Expectation) Expectation {
	switch p.Type {
	case schemelib.PortalTypeLdap, schemelib.PortalTypeInner, schemelib.PortalTypeOther:
		out := Expectation{}
		for _, ref := range f.ConnectorRefs {
			name, op, ok := SplitConnectorRef(ref)
			if ok && name == p.Connector && op == "user-auth" {
				out.ConnectorRefs = append(out.ConnectorRefs, ref)
			}
		}
		return out
	case schemelib.PortalTypeBuiltin:
		f.ConnectorRefs = nil
		return f
	default:
		return f
	}
}
