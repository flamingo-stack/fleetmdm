// OPENFRAME(windows-wstep)
package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenframeConfigValidateTenantKMSKey(t *testing.T) {
	t.Parallel()

	const ring = "projects/p/locations/us-central1/keyRings/tenant-secrets/cryptoKeys/"
	cases := []struct {
		name  string
		key   string
		valid bool
	}{
		{"unset", "", true},
		{"the tenant uuid is the key", ring + "{tenantId}", true},
		{"the tenant uuid is part of the key", ring + "{tenantId}-fleet", true},
		{"one key for every tenant", ring + "fleet", true},
		{"one key with a version", ring + "fleet/cryptoKeyVersions/1", false},
		{"no key", ring, false},
		{"two placeholders", ring + "{tenantId}-{tenantId}", false},
		{"placeholder outside the key", "projects/p/locations/l/keyRings/{tenantId}/cryptoKeys/k", false},
		{"unknown placeholder", ring + "{tenantId}-{env}", false},
		{"key version", ring + "{tenantId}/cryptoKeyVersions/1", false},
		{"short name", "{tenantId}", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []error
			OpenframeConfig{TenantKMSKey: tc.key}.Validate(func(err error, _ string) { got = append(got, err) })
			if tc.valid {
				require.Empty(t, got)
				return
			}
			require.Len(t, got, 1)
			require.ErrorContains(t, got[0], "openframe.tenant_kms_key must be")
		})
	}
}

func TestOpenframeTenantKMSKeyFromEnv(t *testing.T) {
	const key = "projects/p/locations/us-central1/keyRings/tenant-secrets/cryptoKeys/" + OpenframeTenantIDPlaceholder

	cfg := loadTestConfig(t, map[string]string{"FLEET_OPENFRAME_TENANT_KMS_KEY": key})

	require.Equal(t, key, cfg.Openframe.TenantKMSKey)
}
