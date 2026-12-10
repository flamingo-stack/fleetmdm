#!/usr/bin/env bash
#
# openframe/scripts/update-ca-bundle.sh: refreshes the CA bundle orbit gives
# osqueryd (see openframe/docs/agent-verify-server-tls.md) from upstream Fleet, whose
# nightly update-certs workflow rebuilds it from Mozilla's root store. Writes both
# copies, orbit/pkg/packaging/certs.pem and orbit/cmd/orbit/openframe_certs.pem, then
# runs check-ca-bundle.sh.
#
# Usage:
#   bash openframe/scripts/update-ca-bundle.sh            # upstream main
#   bash openframe/scripts/update-ca-bundle.sh <commit>   # an upstream commit or tag
#
set -euo pipefail
cd "$(dirname "$0")/../.." || exit 2

ref=${1:-main}
url="https://raw.githubusercontent.com/fleetdm/fleet/$ref/orbit/pkg/cabundle/certs.pem"

tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT

curl -fsSL --retry 3 "$url" -o "$tmp"
if ! grep -q 'Certificate data from Mozilla as of' "$tmp" || ! grep -q 'BEGIN CERTIFICATE' "$tmp"; then
  echo "FAIL $url is not a CA bundle" >&2
  exit 1
fi

cp "$tmp" orbit/pkg/packaging/certs.pem
cp "$tmp" orbit/cmd/orbit/openframe_certs.pem
echo "wrote the bundle from $url ($(grep -m1 'Certificate data from Mozilla as of' "$tmp" | sed 's/^## *//'))"

bash openframe/scripts/check-ca-bundle.sh
