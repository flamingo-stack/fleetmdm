// >>> OPENFRAME(windows-host-mdm): why the PC failed to enroll in Windows MDM — openframe/docs/windows-host-mdm.md

package update

import (
	"time"

	"github.com/rs/zerolog/log"
)

const openframeEnrollErrorResendAfter = time.Hour

type openframeWindowsMDMEnrollErrorReporter interface {
	OpenframeReportWindowsMDMEnrollError(enrollError string) error
}

type openframeEnrollErrorReport struct {
	lastSent   string
	lastSentAt time.Time
}

func (r *openframeEnrollErrorReport) send(client any, enrollErr error, now time.Time) {
	reporter, ok := client.(openframeWindowsMDMEnrollErrorReporter)
	if !ok || enrollErr == nil {
		return
	}
	text := enrollErr.Error()
	if text == r.lastSent && now.Sub(r.lastSentAt) < openframeEnrollErrorResendAfter {
		return
	}
	if err := reporter.OpenframeReportWindowsMDMEnrollError(text); err != nil {
		log.Info().Err(err).Msg("sending the Windows MDM enrollment error to Fleet failed")
		return
	}
	r.lastSent, r.lastSentAt = text, now
}

// <<< OPENFRAME(windows-host-mdm)
