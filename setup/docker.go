// Package setup exposes the Docker installer used by standalone connectors.
package setup

import backend "github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"

type DockerExec = backend.DockerExec
type Component = backend.Component

func NewDockerExec(socket string) *DockerExec { return backend.NewDockerExec(socket) }
