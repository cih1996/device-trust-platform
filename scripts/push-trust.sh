#!/bin/sh
# Fetches Google's attestation roots and revocation status on this host and
# pushes them to the production server, whose own trust-sync cannot reach
# android.googleapis.com. The platform rejects hardware attestation when the
# revocation snapshot is older than 24 hours, so run this every few hours.
# Usage: push-trust.sh <trust-sync binary> <ssh key> <known_hosts> <user@host>
set -eu
sync=${1:?trust-sync binary required}
key=${2:?ssh key required}
hosts=${3:?known_hosts required}
target=${4:?user@host required}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
"$sync" -out "$tmp"
tar -czf - -C "$tmp" attestation-roots.pem attestation-status.json |
  ssh -i "$key" -o IdentitiesOnly=yes -o UserKnownHostsFile="$hosts" -o StrictHostKeyChecking=yes \
      -o BatchMode=yes -o ConnectTimeout=20 "$target" install
