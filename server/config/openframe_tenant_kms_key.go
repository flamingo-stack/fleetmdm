// >>> OPENFRAME(windows-wstep): each tenant's own Cloud KMS key — openframe/docs/mysql-multitenancy-feature.md

package config

import (
	"errors"
	"regexp"
)

const OpenframeTenantIDPlaceholder = "{tenantId}"

var openframeTenantKMSKeyRegexp = regexp.MustCompile(
	`^projects/[^/{}]+/locations/[^/{}]+/keyRings/[^/{}]+/cryptoKeys/[^/{}]*` +
		regexp.QuoteMeta(OpenframeTenantIDPlaceholder) + `[^/{}]*$`)

func (o OpenframeConfig) Validate(initFatal func(err error, msg string)) {
	if o.TenantKMSKey == "" || openframeTenantKMSKeyRegexp.MatchString(o.TenantKMSKey) {
		return
	}
	initFatal(errors.New("openframe.tenant_kms_key must be projects/<project>/locations/<location>/keyRings/<ring>/cryptoKeys/<key>, "+
		"with "+OpenframeTenantIDPlaceholder+" once in the key and without a key version"),
		"validate the tenant Cloud KMS key configuration")
}

// <<< OPENFRAME(windows-wstep)
