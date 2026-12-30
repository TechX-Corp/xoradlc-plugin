#!/bin/sh
# The release tag of HEAD: the one it has, else Version in config.go when it is newer than every release
# (a minor or major bump), else the newest release's patch + 1.
set -eu
newest() { grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sort -t. -k1.2,1n -k2,2n -k3,3n | tail -n 1; }

here=$(git tag --points-at HEAD | newest)
if [ -n "$here" ]; then echo "$here"; exit 0; fi

last=$(git tag | newest)
asked=v$(sed -n 's/^var Version[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' internal/config/config.go)
if ! echo "$asked" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$'; then
  echo "Version in internal/config/config.go must be X.Y.Z, got: ${asked#v}" >&2
  exit 1
fi
if [ "$asked" != "$last" ] && [ "$(printf '%s\n%s\n' "$last" "$asked" | newest)" = "$asked" ]; then
  echo "$asked"
else
  echo "${last%.*}.$((${last##*.} + 1))"
fi
