#!/usr/bin/env bash
# Runs inside the image of the Dockerfile next to it; see repo.sh.
set -euo pipefail
shopt -s nullglob

key=$MYNA_GPG_KEY
url=$MYNA_REPO_URL
debs=(/in/*.deb)
rpms=(/in/*.rpm)
if (( ${#debs[@]} == 0 || ${#rpms[@]} == 0 )); then
  echo "no .deb or no .rpm in the packages folder" >&2
  exit 1
fi

# A copy of the keyring, so gpg never writes to the owner's and no agent socket is shared.
export GNUPGHOME=$(mktemp -d)
tar -C /gnupg --exclude='S.*' --exclude='*.lock' --exclude=random_seed -cf - . | tar -C "$GNUPGHOME" -xf -
gpg=(gpg --batch --yes --pinentry-mode loopback --digest-algo SHA512 --local-user "$key")
extra="--batch --pinentry-mode loopback"
if [[ -n ${MYNA_GPG_PASSPHRASE_FILE:-} ]]; then
  gpg+=(--passphrase-file "$MYNA_GPG_PASSPHRASE_FILE")
  extra+=" --passphrase-file $MYNA_GPG_PASSPHRASE_FILE"
fi

cd /out
rm -rf dists pool rpm myna.asc myna.gpg myna.sources myna.repo

mkdir -p pool/main/m/myna
cp "${debs[@]}" pool/main/m/myna/
for arch in amd64 arm64; do
  dir=dists/stable/main/binary-$arch
  mkdir -p "$dir"
  dpkg-scanpackages --arch "$arch" --multiversion pool > "$dir/Packages"
  gzip -9nc "$dir/Packages" > "$dir/Packages.gz"
done
apt-ftparchive \
  -o APT::FTPArchive::Release::Origin=Ciranda \
  -o APT::FTPArchive::Release::Label=Myna \
  -o APT::FTPArchive::Release::Suite=stable \
  -o APT::FTPArchive::Release::Codename=stable \
  -o APT::FTPArchive::Release::Architectures="amd64 arm64" \
  -o APT::FTPArchive::Release::Components=main \
  -o APT::FTPArchive::Release::Description="Myna" \
  release dists/stable > "$GNUPGHOME/Release"
mv "$GNUPGHOME/Release" dists/stable/Release
"${gpg[@]}" --clearsign -o dists/stable/InRelease dists/stable/Release
"${gpg[@]}" --armor --detach-sign -o dists/stable/Release.gpg dists/stable/Release

mkdir rpm
cp "${rpms[@]}" rpm/
rpmsign --addsign --define "_gpg_name $key" --define "_gpg_path $GNUPGHOME" \
  --define "_gpg_digest_algo sha512" --define "_gpg_sign_cmd_extra_args $extra" rpm/*.rpm
createrepo_c --quiet rpm
"${gpg[@]}" --armor --detach-sign -o rpm/repodata/repomd.xml.asc rpm/repodata/repomd.xml

gpg --armor --export "$key" > myna.asc
gpg --export "$key" > myna.gpg

cat > myna.sources <<SOURCES
Types: deb
URIs: $url
Suites: stable
Components: main
Signed-By: /etc/apt/keyrings/myna.gpg
SOURCES

cat > myna.repo <<REPO
[myna]
name=Myna
baseurl=$url/rpm
enabled=1
gpgcheck=1
repo_gpgcheck=1
gpgkey=$url/myna.asc
REPO
