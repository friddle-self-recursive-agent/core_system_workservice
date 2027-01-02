// Package coredbridge defines the lifecycle shared by cored's delivery adapters.
// Each adapter authenticates its own transport. A bridge is never an identity.
package coredbridge

import (
	"context"
	"errors"
	"fmt"
)

type CoredBridge interface {
	Name() string
	Run(context.Context) error
}

// Serve treats cancellation by the owner as a normal shutdown.
func Serve(ctx context.Context, bridge CoredBridge) error {
	err := bridge.Run(ctx)
	if err == nil || (ctx.Err() != nil && errors.Is(err, ctx.Err())) {
		return nil
	}
	return fmt.Errorf("%s: %w", bridge.Name(), err)
}
