#!/usr/bin/env bash
# Downloads this month's DB-IP Lite City and ASN databases (CC BY 4.0) into
# the geoip directory and keeps the two newest of each. If this month's file
# is not published yet (HTTP 404) last month's is fetched instead. A download
# must be non-empty and look like a MaxMind DB before it replaces anything.
# dhtviz picks up new files within 6 hours without a restart.
set -euo pipefail
DIR="${1:-$(dirname "$0")/../data/geoip}"
MONTH="$(date -u +%Y-%m)"
# GNU date first, BSD date as a fallback; "-01" avoids month-end overflow.
PREV="$(date -u -d "$(date -u +%Y-%m)-01 -1 month" +%Y-%m 2>/dev/null || date -u -v-1m +%Y-%m)"
MIN_BYTES=1000000
mkdir -p "$DIR"
cd "$DIR"
trap 'rm -f -- ./*.part' EXIT

# fetch KIND MONTH: 0 = have it, 2 = not published (404), 1 = failed.
fetch() {
  local f="dbip-$1-lite-$2.mmdb" code
  if [ -s "$f" ]; then return 0; fi
  code=$(curl -sSL --retry 3 --retry-delay 10 --max-time 900 \
    -o "$f.gz.part" -w '%{http_code}' "https://download.db-ip.com/free/$f.gz") || return 1
  if [ "$code" = 404 ]; then return 2; fi
  if [ "$code" != 200 ] || [ ! -s "$f.gz.part" ]; then
    echo "geoip-update: $f: HTTP $code or empty download" >&2
    return 1
  fi
  gunzip -c "$f.gz.part" > "$f.part" || { echo "geoip-update: $f: not valid gzip" >&2; return 1; }
  # A MaxMind DB ends with a metadata block introduced by "MaxMind.com".
  if [ "$(wc -c < "$f.part")" -lt "$MIN_BYTES" ] || ! tail -c 131072 "$f.part" | grep -aq 'MaxMind\.com'; then
    echo "geoip-update: $f: too small or not a MaxMind DB; keeping the old files" >&2
    return 1
  fi
  mv "$f.part" "$f" || return 1 # set -e is off inside "fetch ... || rc=$?"
  rm -f "$f.gz.part"
  echo "downloaded $f"
}

status=0
for kind in city asn; do
  rc=0
  fetch "$kind" "$MONTH" || rc=$?
  if [ "$rc" = 2 ]; then
    echo "geoip-update: $kind $MONTH is not published yet; trying $PREV"
    rc=0
    fetch "$kind" "$PREV" || rc=$?
    # Not having the previous month either is only a failure if nothing is
    # on disk at all.
    if [ "$rc" = 2 ] && ls dbip-"$kind"-lite-*.mmdb >/dev/null 2>&1; then rc=0; fi
  fi
  if [ "$rc" != 0 ]; then
    echo "geoip-update: could not update $kind" >&2
    status=1
  fi
done
for kind in city asn; do
  ls -1 dbip-"$kind"-lite-*.mmdb 2>/dev/null | sort | head -n -2 | xargs -r rm -f
done
exit "$status"
