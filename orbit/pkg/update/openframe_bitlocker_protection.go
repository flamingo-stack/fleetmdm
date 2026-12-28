// >>> OPENFRAME(windows-disk-encryption): BitLocker protection of a drive Windows encrypted by itself — openframe/docs/windows-disk-encryption.md

package update

import (
	"time"

	"github.com/rs/zerolog/log"
)

type openframeBitLockerProtection struct {
	turnOnFn      func(volumeID string) (bool, error)
	pendingVolume string
	lastTry       time.Time
}

// openframeTurnProtectionOn is called only once Fleet has the volume's recovery key, with w.mu held.
func (w *windowsMDMBitlockerConfigReceiver) openframeTurnProtectionOn(volume string) {
	p := &w.openframeProtection
	if p.turnOnFn == nil {
		return
	}

	p.lastTry = time.Now()
	turnedOn, err := p.turnOnFn(volume)
	if err != nil {
		p.pendingVolume = volume
		log.Error().Err(err).Msgf("BitLocker protection of %s is off and can't be turned on, will retry", volume)
		return
	}
	p.pendingVolume = ""
	if turnedOn {
		log.Info().Msgf("turned BitLocker protection of %s on", volume)
	}
}

// openframeRetryProtection tries again also when Fleet no longer asks to encrypt, as it has the key by then.
func (w *windowsMDMBitlockerConfigReceiver) openframeRetryProtection() {
	if !w.mu.TryLock() {
		return
	}
	defer w.mu.Unlock()

	p := &w.openframeProtection
	if p.pendingVolume == "" || time.Since(p.lastTry) <= w.Frequency {
		return
	}
	w.openframeTurnProtectionOn(p.pendingVolume)
}

// <<< OPENFRAME(windows-disk-encryption)
