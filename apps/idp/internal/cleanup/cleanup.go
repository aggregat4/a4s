package cleanup

import (
	"context"
	"github.com/aggregat4/a4s/apps/idp/internal/domain"
	"github.com/aggregat4/a4s/apps/idp/internal/logging"
	"github.com/aggregat4/a4s/apps/idp/internal/repository"
	"time"
)

const revokedRefreshTokenRetention = 30 * 24 * time.Hour

// CleanupJob regularly deletes what has expired.
type CleanupJob struct {
	store  *repository.Store
	config domain.Configuration
}

var logger = logging.ForComponent("cleanup.job")

func NewCleanupJob(store *repository.Store, config domain.Configuration) *CleanupJob {
	return &CleanupJob{store: store, config: config}
}

// Run cleans up at every interval until the context ends.
func (j *CleanupJob) Run(ctx context.Context) {
	ticker := time.NewTicker(j.config.CleanupConfig.CleanupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := j.cleanup(); err != nil {
				logging.Error(logger, "Error during cleanup: {Error}", err)
			}
		}
	}
}

func (j *CleanupJob) cleanup() error {
	if err := j.store.DeleteExpiredVerificationTokens(); err != nil {
		return err
	}
	if err := j.store.DeleteUnverifiedUsers(j.config.CleanupConfig.UnverifiedUserMaxAge); err != nil {
		return err
	}
	if err := j.store.DeleteExpiredEmailTracking(j.config.EmailRateLimitConfig.BlockPeriod); err != nil {
		return err
	}
	if err := j.store.DeleteExpiredAuthorizationCodes(); err != nil {
		return err
	}
	if err := j.store.DeleteExpiredRefreshTokens(); err != nil {
		return err
	}
	if err := j.store.DeleteOldRevokedRefreshTokens(revokedRefreshTokenRetention); err != nil {
		return err
	}
	return nil
}
