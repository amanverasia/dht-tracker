#!/bin/sh
set -eu
project=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
observatory="$project/observatory"

mountpoint -q /mnt/volume1
if systemctl --quiet is-active dht-tracker-observatory.service; then exit 0; fi
exec sudo -n systemd-run --quiet --collect --unit=dht-tracker-observatory --uid="$(id -un)" \
    --description='DHT Tracker Observatory' --working-directory="$observatory" \
    --property="RequiresMountsFor=$project" \
    --property=Restart=on-failure --property=RestartSec=5s --property=TimeoutStopSec=45s \
    --property=NoNewPrivileges=yes --property=ProtectHome=yes --property=ProtectSystem=strict \
    --property="ReadWritePaths=$observatory/data" \
    --property=MemoryHigh=1G --property=MemoryMax=2G --setenv=GOMEMLIMIT=768MiB \
    --property="StandardOutput=append:$project/logs/observatory.log" --property=StandardError=inherit \
    "$observatory/bin/dhtviz" -config "$observatory/config/production.toml"
