package gc

import (
	"context"
	"time"

	"github.com/looplj/axonhub/internal/authz"
	"github.com/looplj/axonhub/internal/ent"
	"github.com/looplj/axonhub/internal/ent/schema/schematype"
	"github.com/looplj/axonhub/internal/log"
	"github.com/looplj/axonhub/internal/pkg/xtime"
	"github.com/looplj/axonhub/internal/server/biz"
)

func (w *Worker) runAutomaticCleanup(ctx context.Context) {
	ctx = authz.WithSystemBypass(ctx, "gc-cleanup")
	w.runCleanup(ctx, false, nil)
}

// A different instance may have disabled cleanup while this instance still
// caches the old policy. Finish the uncached read before deleting any payloads.
func (w *Worker) cleanupPolicy(ctx context.Context) (*biz.StoragePolicy, error) {
	var policy *biz.StoragePolicy
	err := w.SystemService.RunInTransaction(ctx, func(txCtx context.Context) error {
		var err error
		policy, err = w.SystemService.StoragePolicy(txCtx)
		return err
	})
	return policy, err
}

func (w *Worker) runResponseChunkCleanup(ctx context.Context) {
	ctx = authz.WithSystemBypass(ctx, "gc-cleanup")
	ctx = schematype.SkipSoftDelete(ent.NewContext(ctx, w.Ent))
	policy, err := w.cleanupPolicy(ctx)
	if err != nil {
		log.Error(ctx, "Failed to get storage policy for response chunk cleanup", log.Cause(err))
		return
	}

	for _, option := range policy.CleanupOptions {
		if option.ResourceType == biz.CleanupResourceResponseChunks && option.Enabled && option.KeepOneHour {
			// SQLite compares timestamps as text. Match the UTC created_at default.
			if err := w.cleanupBodyPayloadsBefore(ctx, bodyPayloadChunks, xtime.UTCNow().Add(-time.Hour)); err != nil {
				log.Error(ctx, "Failed to clean up expired response chunks", log.Cause(err))
			}
			return
		}
	}
}
