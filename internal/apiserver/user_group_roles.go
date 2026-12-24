package apiserver

import (
	"context"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func (d *deps) directoryGroupRoles(ctx context.Context, session *usersys.LoginSession) []string {
	if session == nil || d.o.perm == nil || d.sch == nil {
		return nil
	}
	name, global := strings.CutPrefix(session.User, "user/global/")
	if !global || name == "" || strings.Contains(name, "/") {
		return nil
	}
	source, memberID, verified := strings.Cut(session.AuthSource, "/")
	if !verified || memberID == "" {
		return nil
	}
	snapshot := d.o.perm.Snapshot()
	if snapshot == nil {
		return nil
	}
	var groups []*permission.Group
	for _, group := range snapshot.Groups {
		if binding := group.Directory; binding != nil && !binding.Missing &&
			len(group.Roles) != 0 && binding.Source == source {
			groups = append(groups, group)
		}
	}
	if len(groups) == 0 {
		return nil
	}
	settings, generation := d.sch.UserSystem()
	switch settings.Portal.Type {
	case "ldap":
		if source != usersys.LDAPDirectorySource(settings) || d.objects == nil {
			return nil
		}
		user, err := d.objects.Get(ctx, schemelib.KindUser, "global", name)
		if err != nil || user == nil {
			return nil
		}
		binding, err := usersys.ReadDirectoryIdentity(user.Content)
		if err != nil || binding == nil || binding.Connector != settings.Portal.Connector || binding.EntryUUID != memberID {
			return nil
		}
	case "sso":
		if settings.SSOGroupTokenRef == "" || d.o.authnCfg == nil {
			return nil
		}
		cfg, err := d.o.authnCfg()
		if err != nil || cfg == nil || source != cfg.DirectorySource() {
			return nil
		}
	default:
		return nil
	}
	if generation != d.sch.Generation() {
		return nil
	}
	var roles []string
	for _, group := range groups {
		if group.Directory.Contains(name, memberID) &&
			(settings.Portal.Type == schemelib.PortalTypeLdap || slices.Contains(session.Groups, group.Directory.Name)) {
			roles = append(roles, group.Roles...)
		}
	}
	slices.Sort(roles)
	return slices.Compact(roles)
}
