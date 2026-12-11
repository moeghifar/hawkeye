#!/usr/bin/env bash
# Bootstraps the local Garage node: cluster layout, bucket, and the fixed dev
# key from .env.example. Run once after the first `docker compose up -d`; it is
# idempotent enough to re-run, and deleting the garage volumes resets it.
#
#     ./infra/garage/garage-init.sh
#
# The Garage image is FROM scratch and has no shell, so this is a host-side
# script driving `docker compose exec` rather than a service in the compose
# file.
#
# The key is a fixed placeholder rather than a generated one so a fresh clone
# boots with the credentials .env.example already carries — never reuse it for
# anything real.
set -euo pipefail

SERVICE=${GARAGE_SERVICE:-hawkeye-garage}
BUCKET=${SASN_S3_BUCKET:-hawkeye}
KEY_NAME=${GARAGE_KEY_NAME:-hawkeye-dev}
ACCESS_KEY=${SASN_S3_ACCESS_KEY:-GK0000000000000000000000de}
SECRET_KEY=${SASN_S3_SECRET_KEY:-0000000000000000000000000000000000000000000000000000000000000002}

G() { docker compose exec -T "$SERVICE" /garage "$@"; }

# 1. Give the single node a layout — Garage refuses writes without one.
if ! G layout show | grep -q 'dc1'; then
    G layout assign -z dc1 -c 1G "$(G node id -q | cut -d@ -f1)"
    G layout apply --version 1
fi

# 2. Create the bucket and import the fixed dev key.
G bucket create "$BUCKET" 2>/dev/null || true
G key import --yes -n "$KEY_NAME" "$ACCESS_KEY" "$SECRET_KEY" 2>/dev/null || true
G bucket allow --read --write --owner "$BUCKET" --key "$KEY_NAME"

echo
echo "Garage ready. bucket=$BUCKET key=$KEY_NAME"
G bucket info "$BUCKET"
