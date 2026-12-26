package apiserver

import (
	"context"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
)

type designBatchContextKey struct{}

// designBatchContext carries deferred lifecycle planning and captured events
// for one explicit document batch. Events still reach index/audit subscribers;
// only ChangePlan creation is deferred to one coalesced batch input.
type designBatchContext struct {
	DeferPlan bool
	Events    []eventbus.Event
}

func withDesignBatch(rctx context.Context) context.Context {
	return context.WithValue(rctx, designBatchContextKey{}, &designBatchContext{DeferPlan: true})
}

func designBatchOf(ctx context.Context) *designBatchContext {
	if ctx == nil {
		return nil
	}
	v, _ := ctx.Value(designBatchContextKey{}).(*designBatchContext)
	return v
}
