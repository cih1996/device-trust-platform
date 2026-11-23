#!/bin/sh
# Installs an attestation trust snapshot pushed from a host that can reach
# android.googleapis.com (the server cannot). Reads a gzip tar with
# attestation-roots.pem and attestation-status.json on stdin; restarts the
# platform only when the roots change (they are loaded at startup, the
# revocation status is read on every verification).
# Installed as /usr/local/bin/devicetrust-trust-install, run through a
# forced-command SSH key: see OPERATIONS.md.
set -eu
dir=/var/lib/devicetrust/trust
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
head -c 16777216 | tar -xzf - -C "$tmp" attestation-roots.pem attestation-status.json
grep -q "BEGIN CERTIFICATE" "$tmp/attestation-roots.pem"
entries=$(python3 -c 'import json,sys
d=json.load(open(sys.argv[1]))
if not isinstance(d.get("entries"),dict): sys.exit("revocation snapshot missing entries")
print(len(d["entries"]))' "$tmp/attestation-status.json")
restart=0
cmp -s "$tmp/attestation-roots.pem" "$dir/attestation-roots.pem" || restart=1
for f in attestation-roots.pem attestation-status.json; do
  install -o devicetrust -g devicetrust -m 600 "$tmp/$f" "$dir/.$f.new"
  mv "$dir/.$f.new" "$dir/$f"
done
if [ "$restart" = 1 ]; then systemctl restart devicetrust-platform; fi
echo "trust snapshot installed: $entries revocation entries, roots changed: $restart"
