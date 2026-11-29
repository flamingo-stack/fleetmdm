// >>> OPENFRAME(windows-wipe): a wipe reaches one device — openframe/docs/windows-wipe.md

package mysql

import (
	"context"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/jmoiron/sqlx"
)

// openframeCheckWindowsWipeTarget refuses, in OpenFrame mode, a wipe that could reach another machine or
// none: the command is queued by hardware uuid, which several hosts of a team can share, and a wipe
// queued for no enrollment would stay pending forever.
func (ds *Datastore) openframeCheckWindowsWipeTarget(ctx context.Context, tx sqlx.ExtContext, host *fleet.Host) error {
	if !fleet.IsOpenframeModeContext(ctx) {
		return nil
	}
	var shared bool
	if err := sqlx.GetContext(ctx, tx, &shared, `SELECT EXISTS (
		SELECT 1 FROM hosts WHERE uuid = ? AND team_id <=> ? AND id <> ?)`, host.UUID, host.TeamID, host.ID); err != nil {
		return ctxerr.Wrap(ctx, err, "check that no other host shares the hardware uuid")
	}
	if host.UUID == "" || shared {
		return ctxerr.Wrap(ctx, fleet.NewInvalidArgumentError("host_id", "Can't wipe the host because its hardware UUID doesn't identify one device."))
	}
	enrollmentIDs, err := ds.getEnrollmentIDsByHostUUIDDB(ctx, tx, []string{host.UUID})
	if err != nil {
		return ctxerr.Wrap(ctx, err, "find the Windows MDM enrollment to wipe")
	}
	if len(enrollmentIDs) == 0 {
		return ctxerr.Wrap(ctx, fleet.NewInvalidArgumentError("host_id", "Can't wipe the host because it doesn't have MDM turned on."))
	}
	return nil
}

// <<< OPENFRAME(windows-wipe)
