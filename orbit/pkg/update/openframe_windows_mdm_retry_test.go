// OPENFRAME(agent-windows-mdm-retry)
package update

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"
)

const openframeTestPoll = 30 * time.Second

var (
	openframeTestEnroll = fleet.OrbitConfigNotifications{
		NeedsProgrammaticWindowsMDMEnrollment: true,
		WindowsMDMDiscoveryEndpoint:           "https://fleet.example.com",
	}
	openframeTestUnenroll = fleet.OrbitConfigNotifications{NeedsProgrammaticWindowsMDMUnenrollment: true}
	openframeTestMigrate  = fleet.OrbitConfigNotifications{NeedsMDMMigration: true}
)

type openframeTestPC struct {
	receiver *windowsMDMEnrollmentConfigReceiver
	result   error
	attempts []time.Time
}

func newOpenframeTestPC(t *testing.T) *openframeTestPC {
	oldLog := log.Logger
	log.Logger = zerolog.Nop()
	t.Cleanup(func() { log.Logger = oldLog })

	pc := &openframeTestPC{result: errors.New("HTTP error code 429")}
	attempt := func(WindowsMDMEnrollmentArgs) error {
		pc.attempts = append(pc.attempts, time.Now())
		return pc.result
	}
	pc.receiver = &windowsMDMEnrollmentConfigReceiver{
		Frequency:      time.Hour,
		nodeKeyGetter:  &openframeEnrollErrorClient{},
		execEnrollFn:   attempt,
		execUnenrollFn: attempt,
	}
	return pc
}

// poll returns the attempts made while the server asks for the same action for the given time.
func (pc *openframeTestPC) poll(t *testing.T, notifs fleet.OrbitConfigNotifications, d time.Duration) []time.Time {
	pc.attempts = nil
	for range d / openframeTestPoll {
		require.NoError(t, pc.receiver.Run(&fleet.OrbitConfig{Notifications: notifs}))
		time.Sleep(openframeTestPoll)
	}
	return pc.attempts
}

func TestOpenframeWindowsMDMRetryBacksOff(t *testing.T) {
	for name, notifs := range map[string]fleet.OrbitConfigNotifications{
		"enroll":   openframeTestEnroll,
		"unenroll": openframeTestUnenroll,
		"migrate":  openframeTestMigrate,
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pc := newOpenframeTestPC(t)

				failed := pc.poll(t, notifs, 12*time.Hour)
				require.Greater(t, len(failed), 10, "it never stops retrying")
				waited := time.Duration(0)
				for i := 1; i < len(failed); i++ {
					wait := failed[i].Sub(failed[i-1])
					require.Greater(t, wait, openframeTestPoll, "attempt %d comes at the next poll", i)
					require.GreaterOrEqual(t, wait, min(waited, 40*time.Minute), "the wait before attempt %d shrinks", i)
					require.LessOrEqual(t, wait, time.Hour+openframeTestPoll, "the wait before attempt %d is over the limit", i)
					waited = wait
				}
				require.LessOrEqual(t, failed[1].Sub(failed[0]), 2*time.Minute, "the first wait is short")
				require.GreaterOrEqual(t, waited, 40*time.Minute, "the wait grows up to the limit")

				pc.result = nil
				succeeded := pc.poll(t, notifs, time.Hour+openframeTestPoll)
				require.Len(t, succeeded, 1)

				pc.result = errors.New("HTTP error code 404")
				failed = pc.poll(t, notifs, 2*time.Hour)
				require.Greater(t, len(failed), 1)
				require.Greater(t, failed[0].Sub(succeeded[0]), time.Hour, "a success still holds for an hour")
				require.LessOrEqual(t, failed[1].Sub(failed[0]), 2*time.Minute, "a success starts the waits over")
			})
		})
	}
}

func TestOpenframeWindowsMDMRetrySpreadsPCs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lastWaits := make(map[time.Duration]bool)
		for range 20 {
			failed := newOpenframeTestPC(t).poll(t, openframeTestEnroll, 12*time.Hour)
			lastWaits[failed[len(failed)-1].Sub(failed[len(failed)-2])] = true
		}
		require.Greater(t, len(lastWaits), 4, "PCs at the limit wait the same time")
	})
}

func TestOpenframeWindowsMDMRetryIsPerAction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pc := newOpenframeTestPC(t)
		pc.poll(t, openframeTestEnroll, 12*time.Hour)

		start := time.Now()
		failed := pc.poll(t, openframeTestUnenroll, 5*time.Minute)
		require.Greater(t, len(failed), 1)
		require.Equal(t, start, failed[0], "a failing enrollment does not delay an unenrollment")
		require.LessOrEqual(t, failed[1].Sub(failed[0]), 2*time.Minute)
	})
}
