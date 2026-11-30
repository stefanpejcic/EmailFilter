#!/bin/sh
# SPDX-License-Identifier: MIT
# Checks one address with EmailFilter for Exim's ${run}: prints the address
# and exits 0 when it is accepted, exits 1 when it is rejected.
# If EmailFilter cannot be reached the address is accepted, so an outage
# never stops mail.
#
#   emailfilter-check.sh user@example.com
#
# Settings: EMAILFILTER_URL (default http://127.0.0.1:8000), EMAILFILTER_API_KEY.
# Needs curl and jq.
set -u

addr="${1:-}"
[ -n "$addr" ] || { echo "usage: $0 address" >&2; exit 2; }
url="${EMAILFILTER_URL:-http://127.0.0.1:8000}"

# jq builds the JSON, so quotes or backslashes in the address cannot break it
body=$(jq -cn --arg e "$addr" '{email: $e}') || exit 2

verdict=$(curl -fsS --max-time 15 -X POST "$url/filter-email" \
  -H "Content-Type: application/json" \
  ${EMAILFILTER_API_KEY:+-H "X-API-Key: $EMAILFILTER_API_KEY"} \
  --data-binary "$body" | jq -r '.verdict // empty')

case "$verdict" in
  rejected) exit 1 ;;
  accepted) printf '%s\n' "$addr" ;;
  *)
    echo "emailfilter unreachable or invalid answer, accepting $addr" >&2
    printf '%s\n' "$addr"
    ;;
esac
