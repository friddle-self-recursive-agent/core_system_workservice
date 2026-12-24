package main

import (
	"context"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func (b *connectorAuthBridge) LDAPAdminGroupExists(ctx context.Context, settings scheme.UserSystemLDAP, group string) bool {
	ctx, cancel := context.WithTimeout(ctx, connectorAuthTimeout)
	defer cancel()
	raw, err := b.invokeLDAP(ctx, settings, "group-get", map[string]any{"group": group})
	_, ok := usersys.DirectoryGroup(raw, group)
	return err == nil && ok
}

func (b *connectorAuthBridge) LDAPRoles(ctx context.Context, sess *usersys.LoginSession) []string {
	if b.scheme == nil || sess == nil || !strings.HasPrefix(sess.AuthSource, usersys.LDAPSessionPrefix) {
		return nil
	}
	settings, _ := b.scheme.UserSystem()
	group, connector := settings.LDAP.AdminGroup, settings.Portal.Connector
	source, _, _ := strings.Cut(sess.AuthSource, "/")
	if settings.Portal.Type != schemelib.PortalTypeLdap || group == "" || source != usersys.LDAPDirectorySource(settings) {
		return nil
	}
	user := sess.User[strings.LastIndexByte(sess.User, '/')+1:]
	ctx, cancel := context.WithTimeout(ctx, connectorAuthTimeout)
	defer cancel()
	directoryGroup, err := b.ReadDirectory(ctx, connector, "group-get", group)
	if err != nil {
		return nil
	}
	person, err := b.ReadDirectory(ctx, connector, "user-get", user)
	if err != nil || !usersys.LDAPGroupMember(person, directoryGroup, user, group) {
		return nil
	}
	current, _ := b.scheme.UserSystem()
	if current.Portal.Type != schemelib.PortalTypeLdap || current.LDAP.AdminGroup != group || usersys.LDAPDirectorySource(current) != source {
		return nil
	}
	return []string{permission.DefaultAdmin}
}
