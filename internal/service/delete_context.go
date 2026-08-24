package service

import (
	"context"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/snapshot"
)

// deleteRequest keeps the engine call and its context lifecycle together.
type deleteRequest struct {
	ctx    context.Context
	cancel context.CancelFunc
	engine snapshot.Engine
	source *domain.SourceDatabase
	ref    string
}

func newDeleteRequest(parent context.Context, engine snapshot.Engine, source *domain.SourceDatabase, ref string) *deleteRequest {
	ctx, cancel := context.WithCancel(parent)
	return &deleteRequest{
		ctx:    ctx,
		cancel: cancel,
		engine: engine,
		source: source,
		ref:    ref,
	}
}

func (r *deleteRequest) Context() context.Context {
	return r.ctx
}

func (r *deleteRequest) Engine() snapshot.Engine {
	return r.engine
}

func (r *deleteRequest) Source() *domain.SourceDatabase {
	return r.source
}

func (r *deleteRequest) Reference() string {
	return r.ref
}

func (r *deleteRequest) Cancel() {
	r.cancel()
}

// Execute invokes the engine Delete. It deliberately does not cancel its own
// context here: the deleteRequest's context is owned by deleteSnapshot, which
// runs `defer req.Cancel()` for cleanup once the call returns. Cancelling before
// Delete would hand a context-err to a context-respecting engine, making every
// successful deletion appear to fail (context.Canceled) and forcing the release
// into the failed/retry path even though the engine was available.
func (r *deleteRequest) Execute() error {
	return r.Engine().Delete(r.Context(), r.Source(), r.Reference())
}

func deleteSnapshot(ctx context.Context, engine snapshot.Engine, source *domain.SourceDatabase, ref string) error {
	req := newDeleteRequest(ctx, engine, source, ref)
	defer req.Cancel()
	return req.Execute()
}
