// Package usersys exposes the shared Authentik client to standalone connectors.
package usersys

import backend "github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"

type Authentik = backend.Authentik
type AuthentikConfig = backend.AuthentikConfig
type SecretResolver = backend.SecretResolver

func NewAuthentik(resolver SecretResolver, cfg AuthentikConfig) *Authentik {
	return backend.NewAuthentik(resolver, cfg)
}
