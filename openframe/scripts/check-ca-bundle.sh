#!/usr/bin/env bash
#
# openframe/scripts/check-ca-bundle.sh: fails when the CA bundle orbit gives
# osqueryd (see openframe/docs/agent-verify-server-tls.md) has fallen behind
# Mozilla's root store: it holds an expired root, or a root that curl's extract of
# Mozilla's store no longer carries. Roots Mozilla added that the bundle lacks are
# listed but do not fail the check.
#
# Usage:
#   bash openframe/scripts/check-ca-bundle.sh                 # compares with https://curl.se/ca/cacert.pem
#   bash openframe/scripts/check-ca-bundle.sh reference.pem   # compares with a local copy
#
# Fix a failure with openframe/scripts/update-ca-bundle.sh.
#
set -euo pipefail
if [ $# -ge 1 ]; then
  reference="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
fi
cd "$(dirname "$0")/../.." || exit 2

BUNDLE=orbit/pkg/packaging/certs.pem
COPY=orbit/cmd/orbit/openframe_certs.pem
REFERENCE_URL=https://curl.se/ca/cacert.pem

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

if ! cmp -s "$BUNDLE" "$COPY"; then
  echo "FAIL $COPY differs from $BUNDLE: run openframe/scripts/update-ca-bundle.sh" >&2
  exit 1
fi

if [ $# -eq 0 ]; then
  reference="$work/cacert.pem"
  if ! curl -fsSL --retry 3 "$REFERENCE_URL" -o "$reference"; then
    echo "FAIL could not fetch the reference bundle from $REFERENCE_URL (not a bundle problem)" >&2
    exit 2
  fi
fi

# Writes one line per certificate of a PEM bundle: SHA-256 fingerprint, a tab, the subject.
# With "expired" as the second argument, writes only the certificates that have expired.
list_certs() {
  local dir
  dir=$(mktemp -d "$work/split.XXXXXX")
  awk -v dir="$dir" '
    /-----BEGIN CERTIFICATE-----/ { n++; file = sprintf("%s/%04d.pem", dir, n) }
    file != "" { print > file }
    /-----END CERTIFICATE-----/ { close(file); file = "" }
  ' "$1"
  local cert fingerprint subject
  for cert in "$dir"/*.pem; do
    [ -e "$cert" ] || continue
    if [ "$2" = expired ] && openssl x509 -in "$cert" -noout -checkend 0 >/dev/null; then
      continue
    fi
    fingerprint=$(openssl x509 -in "$cert" -noout -fingerprint -sha256 | sed 's/^.*=//; s/://g')
    subject=$(openssl x509 -in "$cert" -noout -subject | sed 's/^subject= *//')
    printf '%s\t%s\n' "$fingerprint" "$subject"
  done | sort
}

list_certs "$BUNDLE" all >"$work/bundle.txt"
list_certs "$BUNDLE" expired >"$work/expired.txt"
list_certs "$reference" all >"$work/reference.txt"

if [ ! -s "$work/bundle.txt" ]; then
  echo "FAIL $BUNDLE holds no certificates" >&2
  exit 1
fi
if [ ! -s "$work/reference.txt" ]; then
  echo "FAIL the reference bundle holds no certificates" >&2
  exit 2
fi

join -t "$(printf '\t')" -v 1 "$work/bundle.txt" "$work/reference.txt" >"$work/removed.txt"
join -t "$(printf '\t')" -v 2 "$work/bundle.txt" "$work/reference.txt" >"$work/added.txt"

echo "bundle: $(wc -l <"$work/bundle.txt" | tr -d ' ') roots, reference: $(wc -l <"$work/reference.txt" | tr -d ' ') roots"
echo "($(grep -m1 'Certificate data from Mozilla as of' "$reference" | sed 's/^## *//' || true))"

report() {
  [ -s "$2" ] || return 0
  echo "$1:"
  cut -f2 "$2" | sed 's/^/  /'
}
report "Expired roots in the bundle" "$work/expired.txt"
report "Roots in the bundle that Mozilla's store no longer carries" "$work/removed.txt"
report "Roots in Mozilla's store that the bundle lacks (not a failure)" "$work/added.txt"

if [ -s "$work/expired.txt" ] || [ -s "$work/removed.txt" ]; then
  echo "FAIL the CA bundle is behind Mozilla's root store: run openframe/scripts/update-ca-bundle.sh" >&2
  exit 1
fi
echo "PASS the CA bundle is current"
