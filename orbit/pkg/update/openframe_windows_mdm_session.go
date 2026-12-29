// >>> OPENFRAME(agent-windows-mdm-session): enroll in Windows MDM only while a user session is active — openframe/docs/agent-windows-mdm-session.md

package update

import (
	"errors"
	"time"

	"github.com/rs/zerolog/log"
)

var errOpenframeNoActiveSession = errors.New("no user session is active")

// openframeRequireActiveSession ignores a failed check, so that it cannot stop a PC from enrolling.
func openframeRequireActiveSession(active bool, checkErr error) error {
	if checkErr != nil {
		log.Info().Err(checkErr).Msg("could not check for an active user session, enrolling Windows device anyway")
		return nil
	}
	if !active {
		return errOpenframeNoActiveSession
	}
	return nil
}

// openframeLogNoSession logs at most once per Frequency, as every config poll of a waiting PC gets here.
func (w *windowsMDMEnrollmentConfigReceiver) openframeLogNoSession() {
	if time.Since(w.openframeNoSessionLoggedAt) <= w.Frequency {
		return
	}
	w.openframeNoSessionLoggedAt = time.Now()
	log.Info().Msg("waiting to enroll Windows device, no user session is active (nobody is signed in or the session is disconnected)")
}

// <<< OPENFRAME(agent-windows-mdm-session)
