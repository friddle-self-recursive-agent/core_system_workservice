package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/objectmanager"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

func newManagedObjects(sch *scheme.Scheme) *objectmanager.Manager {
	return objectmanager.New(sch, map[string]objectmanager.Build{
		schemelib.KindUser: func(o *repository.Object, _ func(objectmanager.Key) *repository.Object) (any, error) {
			return o, nil
		},
		schemelib.KindConnectorOps: buildManagedConnector,
		schemelib.KindProvider:     nil,
		schemelib.KindWorkService:  nil,
		schemelib.KindInterface:    nil,
		schemelib.KindConnectorScheme: func(o *repository.Object, _ func(objectmanager.Key) *repository.Object) (any, error) {
			var contract connectors.ConnectorScheme
			if err := yaml.Unmarshal(o.Content, &contract); err != nil {
				return nil, fmt.Errorf("ConnectorScheme 声明不可解析")
			}
			if contract.Name == "" {
				contract.Name = o.Name
			}
			if err := contract.Validate(); err != nil {
				return nil, err
			}
			return &contract, nil
		},
	})
}

type managedUserObjects struct{ manager *objectmanager.Manager }

func (s managedUserObjects) Get(ctx context.Context, kind, scope, name string) (*repository.Object, error) {
	value, err := s.manager.Get(ctx, objectmanager.Key{Kind: kind, Scope: scope, Name: name})
	if err != nil {
		return nil, err
	}
	return value.(*repository.Object), nil
}

func buildManagedConnector(o *repository.Object, read func(objectmanager.Key) *repository.Object) (any, error) {
	var decl schemelib.ConnectorReferences
	if err := yaml.Unmarshal(o.Content, &decl); err != nil {
		return nil, fmt.Errorf("ConnectorOps %s 声明不可解析", o.Name)
	}
	for _, ref := range []struct{ kind, word string }{
		{schemelib.KindWorkService, decl.Spec.WorkService}, {schemelib.KindProvider, decl.Spec.Provider}, {schemelib.KindProvider, decl.Spec.Auth.Provider},
	} {
		if ref.word == "" {
			continue
		}
		key := managedRef(ref.kind, ref.word, "global")
		read(key)
	}
	for _, ref := range decl.Spec.Implements {
		key := managedRef(schemelib.KindInterface, ref, "builtin")
		read(key)
	}
	return parseConnectorAuthConfig(o)
}

func managedRef(kind, ref, defaultScope string) objectmanager.Key {
	parts := strings.Split(strings.TrimSpace(ref), "/")
	if len(parts) > 1 && strings.EqualFold(parts[0], kind) {
		parts = parts[1:]
	}
	if len(parts) == 1 {
		return objectmanager.Key{Kind: kind, Scope: defaultScope, Name: parts[0]}
	}
	return objectmanager.Key{Kind: kind, Scope: strings.Join(parts[:len(parts)-1], "/"), Name: parts[len(parts)-1]}
}

func userPortalReader(sch *scheme.Scheme) func(context.Context) (usersys.Portal, error) {
	return func(ctx context.Context) (usersys.Portal, error) {
		userSystem, _ := sch.UserSystem()
		return usersys.Portal(userSystem.Portal), nil
	}
}
