#!/usr/bin/env bash
# repo.sh <packages> <site>: writes the APT and RPM repository of pkg.ciranda.dev into <site> from the release .deb
# and .rpm files in <packages>, in Docker.
# MYNA_GPG_KEY: fingerprint of the signing key in the keyring at GNUPGHOME (default ~/.gnupg), which is only read.
# MYNA_GPG_PASSPHRASE_FILE: a file holding the key's passphrase, when it has one.
# MYNA_REPO_URL: where <site> is served, for the .sources and .repo files (default https://pkg.ciranda.dev).
set -euo pipefail

usage="usage: MYNA_GPG_KEY=<fingerprint> repo.sh <packages> <site>"
in=$(cd "${1:?$usage}" && pwd)
mkdir -p "${2:?$usage}"
out=$(cd "$2" && pwd)
: "${MYNA_GPG_KEY:?$usage}"
here=$(cd "$(dirname "$0")" && pwd)
gnupg=$(cd "${GNUPGHOME:-$HOME/.gnupg}" && pwd)

docker build -q -t myna-repo-tools "$here" >/dev/null
args=(--rm --user "$(id -u):$(id -g)"
  -v "$in:/in:ro" -v "$out:/out" -v "$gnupg:/gnupg:ro" -v "$here/build-repo.sh:/build-repo.sh:ro"
  -e MYNA_GPG_KEY -e MYNA_REPO_URL="${MYNA_REPO_URL:-https://pkg.ciranda.dev}")
if [[ -n ${MYNA_GPG_PASSPHRASE_FILE:-} ]]; then
  args+=(-v "$(cd "$(dirname "$MYNA_GPG_PASSPHRASE_FILE")" && pwd)/$(basename "$MYNA_GPG_PASSPHRASE_FILE"):/passphrase:ro"
    -e MYNA_GPG_PASSPHRASE_FILE=/passphrase)
fi
docker run "${args[@]}" myna-repo-tools bash /build-repo.sh
