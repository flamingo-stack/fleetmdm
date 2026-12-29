// OPENFRAME(agent-windows-mdm-session)
package update

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"
)

func TestOpenframeWindowsMDMWaitsForSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pc := newOpenframeTestPC(t)
		client := &openframeEnrollErrorClient{}
		pc.receiver.nodeKeyGetter = client
		var logBuf bytes.Buffer
		log.Logger = zerolog.New(&logBuf)

		pc.result = errOpenframeNoActiveSession
		checks := pc.poll(t, openframeTestEnroll, 12*time.Hour)
		require.Len(t, checks, int(12*time.Hour/openframeTestPoll), "every config poll checks again")
		require.Empty(t, client.sent, "a PC without a session is pending in Fleet, not failed")
		lines := strings.Count(logBuf.String(), "no user session is active")
		require.GreaterOrEqual(t, lines, 11, "the log keeps saying why the PC does not enroll")
		require.LessOrEqual(t, lines, 12, "at most one line an hour")

		signedIn := time.Now()
		pc.result = errors.New("HTTP error code 429")
		failed := pc.poll(t, openframeTestEnroll, 5*time.Minute)
		require.Equal(t, signedIn, failed[0], "the first poll with a session enrolls")
		require.Greater(t, len(failed), 1)
		require.LessOrEqual(t, failed[1].Sub(failed[0]), 2*time.Minute, "waiting for a session did not lengthen the wait")
	})
}

func TestOpenframeWindowsMDMNoSessionKeepsRetryWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pc := newOpenframeTestPC(t)
		pc.poll(t, openframeTestEnroll, 12*time.Hour)

		pc.result = errOpenframeNoActiveSession
		pc.poll(t, openframeTestEnroll, 2*time.Hour)

		pc.result = errors.New("HTTP error code 429")
		failed := pc.poll(t, openframeTestEnroll, 3*time.Hour)
		require.Greater(t, len(failed), 1)
		require.GreaterOrEqual(t, failed[1].Sub(failed[0]), 40*time.Minute, "signing out and in does not start the waits over")
	})
}

func TestOpenframeRequireActiveSession(t *testing.T) {
	require.NoError(t, openframeRequireActiveSession(true, nil))
	require.ErrorIs(t, openframeRequireActiveSession(false, nil), errOpenframeNoActiveSession)
	require.NoError(t, openframeRequireActiveSession(false, errors.New("access denied")), "a failed check does not stop the enrollment")
}
