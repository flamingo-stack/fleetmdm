package service

import (
	"context"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/ptr"
)

func loadLabelsFromNames(ctx context.Context, ds fleet.Datastore, labelNames []string, filter fleet.TeamFilter) (map[string]*fleet.Label, error) {
	labelsMap, err := ds.LabelsByName(ctx, labelNames, filter)
	if err != nil {
		return nil, ctxerr.Wrap(ctx, err, "get labels by name")
	}
	// Make sure that all labels were found
	for _, labelName := range labelNames {
		if _, ok := labelsMap[labelName]; !ok {
			return nil, ctxerr.Wrap(ctx, badRequestf("label %q not found", labelName))
		}
	}
	return labelsMap, nil
}

// >>> OPENFRAME(host-assignments): fork-only host-ID validation helper for policy/query host assignments — openframe/docs/architecture-host-assignments.md
func verifyHostsToAssociate(ctx context.Context, ds fleet.Datastore, hostIDs []uint) error {
	_, unknown, err := splitKnownHosts(ctx, ds, hostIDs)
	if err != nil {
		return err
	}
	if len(unknown) > 0 {
		return ctxerr.Wrap(ctx, badRequest("one or more hosts specified in hosts_include_any do not exist"))
	}
	return nil
}

// splitKnownHosts de-duplicates hostIDs and splits them, in order, into the ones that exist and the
// ones that do not. ListHostsLiteByIDs is scoped to the pinned team, so another tenant's host id is
// unknown here, the same as an id that does not exist.
func splitKnownHosts(ctx context.Context, ds fleet.Datastore, hostIDs []uint) (known, unknown []uint, err error) {
	if len(hostIDs) == 0 {
		return nil, nil, nil
	}

	seen := make(map[uint]struct{})
	uniqueHostIDs := make([]uint, 0, len(hostIDs))
	for _, id := range hostIDs {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniqueHostIDs = append(uniqueHostIDs, id)
	}

	hosts, err := ds.ListHostsLiteByIDs(ctx, uniqueHostIDs)
	if err != nil {
		return nil, nil, ctxerr.Wrap(ctx, err, "list hosts by ids")
	}

	found := make(map[uint]struct{}, len(hosts))
	for _, h := range hosts {
		found[h.ID] = struct{}{}
	}
	for _, id := range uniqueHostIDs {
		if _, ok := found[id]; ok {
			known = append(known, id)
		} else {
			unknown = append(unknown, id)
		}
	}
	return known, unknown, nil
}

// <<< OPENFRAME(host-assignments)

func verifyLabelsToAssociate(ctx context.Context, ds fleet.Datastore, entityTeamID *uint, labelNames []string, user *fleet.User) error {
	if len(labelNames) == 0 {
		return nil
	}
	if user == nil {
		return ctxerr.New(ctx, "Authentication required")
	}

	// Remove duplicate names.
	seen := make(map[string]struct{})
	uniqueLabelNames := make([]string, 0, len(labelNames))
	for _, s := range labelNames {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		uniqueLabelNames = append(uniqueLabelNames, s)
	}

	if entityTeamID == nil { // no-team/all-teams entities can only access global labels
		entityTeamID = ptr.Uint(0)
	}

	labels, err := loadLabelsFromNames(ctx, ds, uniqueLabelNames, fleet.TeamFilter{User: user, TeamID: entityTeamID})
	if err != nil {
		return ctxerr.Wrap(ctx, err, "labels by name")
	}

	if len(labels) != len(uniqueLabelNames) {
		return ctxerr.Wrap(ctx, badRequest("one or more labels specified do not exist, or cannot be applied to this entity"))
	}

	return nil
}
