#!/bin/sh
# SPDX-License-Identifier: MIT
# Builds the website, the documentation and the browser demo into _site, or
# the folder given. SITE_URL is the address it is served from, with the path
# it lives under, for canonical links (default: https://emailfilter.pejcic.rs/).
#
#   ./scripts/build-site.sh [outDir]
#   SITE_URL=http://localhost:8080/ ./scripts/build-site.sh && python3 -m http.server -d _site 8080
set -eu
cd "$(dirname "$0")/.."
out="${1:-_site}"
case "$out" in /*) ;; *) out="$PWD/$out" ;; esac
version=$(./scripts/version.sh)

rm -rf "$out"
mkdir -p "$out/lists"

# the demo: EmailFilter compiled to WebAssembly, with the lists it loads
GOOS=js GOARCH=wasm go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$out/emailfilter.wasm" ./cmd/wasm
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" "$out/"
cp lists/*.txt "$out/lists/"
# the RDAP server of every TLD; without it the demo shows no domain ages
if ! curl -fsS --retry 3 -o "$out/rdap-dns.json" https://data.iana.org/rdap/dns.json; then
  echo "warning: no RDAP bootstrap file, domain ages will be unknown" >&2
  echo '{"services":[]}' > "$out/rdap-dns.json"
fi
# the generic list lives in its own repository; site/data has a copy for offline builds
if curl -fsS --retry 3 -o site/data/generic_domains.txt.new \
  https://raw.githubusercontent.com/stefanpejcic/generic-email-domains/main/list.txt \
  && [ -s site/data/generic_domains.txt.new ]; then
  mv site/data/generic_domains.txt.new site/data/generic_domains.txt
else
  rm -f site/data/generic_domains.txt.new
fi

# the pages and docs; this also checks every link
(cd site && go run . -out "$out" -repo ..)
