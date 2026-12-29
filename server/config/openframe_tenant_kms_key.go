// >>> OPENFRAME(windows-wstep): the Cloud KMS key that wraps the tenants' WSTEP keys — openframe/docs/mysql-multitenancy-feature.md

package config

import (
	"errors"
	"regexp"
)

const OpenframeTenantIDPlaceholder = "{tenantId}"

var openframeTenantKMSKeyRegexp = regexp.MustCompile(
	`^projects/[^/{}]+/locations/[^/{}]+/keyRings/[^/{}]+/cryptoKeys/(?:[^/{}]+|[^/{}]*` +
		regexp.QuoteMeta(OpenframeTenantIDPlaceholder) + `[^/{}]*)$`)

func (o OpenframeConfig) Validate(initFatal func(err error, msg string)) {
	if o.TenantKMSKey == "" || openframeTenantKMSKeyRegexp.MatchString(o.TenantKMSKey) {
		return
	}
	initFatal(errors.New("openframe.tenant_kms_key must be projects/<project>/locations/<location>/keyRings/<ring>/cryptoKeys/<key>, "+
		"with "+OpenframeTenantIDPlaceholder+" at most once, in the key, and without a key version"),
		"validate the Windows MDM WSTEP Cloud KMS key configuration")
}

// <<< OPENFRAME(windows-wstep)
