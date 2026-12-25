package email

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/aggregat4/a4s/apps/idp/internal/domain"
	"github.com/aggregat4/a4s/apps/idp/internal/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const address = "somebody@example.com"

// limitedService returns what asks for an email of a type, without sending
// it, and what waits while the server cleans up every hour.
func limitedService(t *testing.T, limits domain.EmailRateLimitConfiguration) (request func(emailType string) error, wait func(hours int)) {
	t.Helper()
	store := &repository.Store{}
	require.NoError(t, store.InitAndVerifyDb(":memory:"))
	t.Cleanup(func() { _ = store.Close() })
	service := NewEmailService(domain.SMTPConfiguration{}, limits, store)
	request = func(emailType string) error {
		if err := service.checkRateLimits(address, emailType); err != nil {
			return err
		}
		return store.TrackEmailAttempt(address, emailType)
	}
	wait = func(hours int) {
		for range hours {
			time.Sleep(time.Hour)
			require.NoError(t, store.DeleteExpiredEmailTracking(limits.BlockPeriod))
		}
	}
	return request, wait
}

func TestAnAddressIsBlockedForTheWholePeriod(t *testing.T) {
	for _, hours := range []int{2, 24, 72} {
		synctest.Test(t, func(t *testing.T) {
			request, wait := limitedService(t, domain.EmailRateLimitConfiguration{
				MaxEmailsPerDay: 100, MaxEmailsPerAddress: 2, BackoffPeriod: time.Minute, BlockPeriod: time.Duration(hours) * time.Hour,
			})
			require.NoError(t, request("verification"))
			require.ErrorContains(t, request("verification"), "please wait")
			time.Sleep(2 * time.Minute)
			require.NoError(t, request("verification"))
			require.ErrorContains(t, request("verification"), "has been blocked")

			for hour := range hours {
				assert.ErrorContains(t, request("verification"), "blocked", "hour %d of %d", hour, hours)
				wait(1)
			}
			time.Sleep(time.Second)
			assert.NoError(t, request("verification"), "after %d hours", hours)
			assert.ErrorContains(t, request("verification"), "please wait", "the count starts again")
		})
	}
}

func TestTheDailyLimitCountsEveryTypeOfEmail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		request, wait := limitedService(t, domain.EmailRateLimitConfiguration{
			MaxEmailsPerDay: 2, MaxEmailsPerAddress: 5, BackoffPeriod: time.Minute, BlockPeriod: time.Hour,
		})
		require.NoError(t, request("verification"))
		require.NoError(t, request("password_reset"))
		assert.ErrorContains(t, request("delete_account"), "daily email limit")
		wait(25)
		assert.NoError(t, request("delete_account"))
	})
}
