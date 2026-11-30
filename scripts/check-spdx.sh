#!/bin/sh
# SPDX-License-Identifier: MIT
# Fails if a source file lacks the SPDX license line near the top.
set -eu
cd "$(dirname "$0")/.."
missing=0
for f in $(git ls-files -co --exclude-standard '*.go' '*.sh' '*.js' '*.cjs' '*.css'); do
  if ! head -n 3 "$f" | grep -q 'SPDX-License-Identifier: MIT'; then
    echo "missing SPDX header: $f"
    missing=1
  fi
done
exit $missing
