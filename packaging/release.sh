#!/usr/bin/env bash
# release.sh <version> <folder>: writes the version and the SHA-256 of the release files in <folder> into the
# Homebrew cask and the winget manifests, and signs the update files into <folder>/manifest.json for the app's
# updater. The file names are in packaging/README.md.
set -euo pipefail

usage="usage: release.sh <version> <folder>"
v=${1:?$usage}
dir=${2:?$usage}
if [[ ! $v =~ ^[0-9]+(\.[0-9]+)*(-[0-9A-Za-z.]+)?$ ]]; then
  echo "version must look like 1.2.3, without a v: $v" >&2
  exit 2
fi
here=$(cd "$(dirname "$0")" && pwd)
root=$(dirname "$here")

# The version lives in each build file the Wails templates wrote and in the Flatpak's manifest and metainfo; a release
# whose files still say another one would never be offered as an upgrade.
stale=()
want() { grep -qF -- "$2" "$root/$1" || stale+=("$1"); }
want build/config.yml "version: \"$v\""
want build/darwin/Info.plist "<string>$v</string>"
want build/linux/nfpm/nfpm.yaml "version: \"$v\""
want build/linux/nfpm/changelog.yaml "semver: $v"
want build/windows/info.json "\"product_version\": \"$v\""
want build/windows/nsis/wails_tools.nsh "INFO_PRODUCTVERSION \"$v\""
want build/windows/wails.exe.manifest "version=\"$v\""
want build/windows/console.manifest "version=\"${v%%-*}.0\""
want build/windows/msix/app_manifest.xml "Version=\"${v%%-*}.0\""
want internal/app/app.go "appVersion = \"$v\""
want build/linux/dev.ciranda.myna.metainfo.xml "<release version=\"$v\""
want packaging/flatpak/dev.ciranda.myna.yml "tag: v$v"
if (( ${#stale[@]} )); then
  printf 'set the version %s in: %s\n' "$v" "${stale[*]}" >&2
  exit 1
fi

sha() {
  local f=$dir/$1
  if [[ ! -f $f ]]; then
    echo "missing $f" >&2
    exit 1
  fi
  if command -v sha256sum >/dev/null; then sha256sum "$f"; else shasum -a 256 "$f"; fi | cut -d' ' -f1
}

# the cask has no "Open Anyway" caveat: only a notarized .dmg may be offered, and only Gatekeeper can say so
if [[ $(uname) != Darwin ]]; then
  echo "run release.sh on a Mac: Gatekeeper checks the .dmg first" >&2
  exit 1
fi
dmg=Myna-$v-macos-universal.dmg
mac=$(sha "$dmg")
verdict=$(spctl -a -t open --context context:primary-signature -vv "$dir/$dmg" 2>&1) || true
if [[ $verdict != *": accepted"* || $verdict != *"source=Notarized Developer ID"* || $verdict == *override=* ]]; then
  printf 'Gatekeeper does not accept %s as notarized; sign and notarize it first:\n%s\n' "$dir/$dmg" "$verdict" >&2
  exit 1
fi
win=$(sha "Myna-$v-windows-installer.exe")

# The files the app updates itself from, signed with the key whose public half the app holds
# (internal/app/update.pub): the macOS .zip is made from the .dmg, so it is the very app that was notarized; each
# Windows .zip holds the myna.exe of its processor from the installer; the AppImages replace themselves.
key=${MYNA_UPDATER_KEY:-$HOME/.ciranda/myna-updater.key}
if [[ ! -f $key ]]; then
  echo "missing the update signing key $key (set MYNA_UPDATER_KEY)" >&2
  exit 1
fi
mnt=$(mktemp -d)
inst=$(mktemp -d)
# what an unfinished run must not leave behind: a half-checked manifest.json and the .new files beside the cask and winget
pending=()
cleanup() {
  hdiutil detach "$mnt" >/dev/null 2>&1 || true
  rmdir "$mnt" 2>/dev/null || true
  rm -rf "$inst"
  rm -f ${pending[@]+"${pending[@]}"}
}
trap cleanup EXIT
hdiutil attach -nobrowse -readonly -mountpoint "$mnt" "$dir/$dmg" >/dev/null
apps=("$mnt"/*.app)
if (( ${#apps[@]} != 1 )) || [[ ! -d ${apps[0]} ]]; then
  echo "$dmg should hold one app" >&2
  exit 1
fi
# the one Mac update file serves both processors, so a one-processor app would break the other's updates
archs=$(lipo -archs "${apps[0]}/Contents/MacOS/myna")
if [[ " $archs " != *" x86_64 "* || " $archs " != *" arm64 "* ]]; then
  echo "the app in $dmg should run on arm64 and x86_64, it has: $archs" >&2
  exit 1
fi
rm -f "$dir/Myna-$v-macos-universal.zip"
ditto -c -k --norsrc --noextattr --keepParent "${apps[0]}" "$dir/Myna-$v-macos-universal.zip"
hdiutil detach "$mnt" >/dev/null
updates=("Myna-$v-macos-universal.zip" "Myna-$v-windows-x64.zip" "Myna-$v-windows-arm64.zip"
  "Myna-$v-linux-x86_64.AppImage" "Myna-$v-linux-aarch64.AppImage")
for f in "${updates[@]}"; do
  sha "$f" >/dev/null
done
for a in x64 arm64; do
  z=Myna-$v-windows-$a.zip
  if [[ $(zipinfo -1 "$dir/$z") != myna.exe ]]; then
    echo "$z should hold myna.exe and nothing else" >&2
    exit 1
  fi
  want=$([[ $a == x64 ]] && echo x86-64 || echo Aarch64)
  if [[ $(unzip -p "$dir/$z" myna.exe | file -b -) != *"$want"* ]]; then
    echo "the myna.exe in $z is not the $a one" >&2
    exit 1
  fi
done
# winget gives both processors the one installer: it must carry the very two myna.exe of the update files
if ! command -v 7zz >/dev/null; then
  echo "release.sh reads the Windows installer with 7-Zip: brew install sevenzip" >&2
  exit 1
fi
7zz x -aou -o"$inst" "$dir/Myna-$v-windows-installer.exe" >/dev/null
exes=("$inst"/myna*.exe)
if (( ${#exes[@]} != 2 )) || [[ ! -f ${exes[0]} ]]; then
  echo "Myna-$v-windows-installer.exe should hold two myna.exe, one per processor" >&2
  exit 1
fi
inner=$(for f in "${exes[@]}"; do shasum -a 256 < "$f"; done | cut -d' ' -f1 | sort)
zipped=$(for a in x64 arm64; do unzip -p "$dir/Myna-$v-windows-$a.zip" myna.exe | shasum -a 256; done | cut -d' ' -f1 | sort)
if [[ $inner != "$zipped" ]]; then
  echo "Myna-$v-windows-installer.exe does not hold the two myna.exe of the windows .zip files; build them together" >&2
  exit 1
fi
# and the two myna.com that PowerShell and cmd run for "myna"; updates leave the installed one, which only runs myna.exe
coms=("$inst"/myna*.com)
kinds=$(for f in "${coms[@]}"; do file -b "$f"; done | sort)
if (( ${#coms[@]} != 2 )) || [[ $kinds != *"(console) Aarch64"*"(console) x86-64"* ]]; then
  echo "Myna-$v-windows-installer.exe should hold two myna.com, console programs for arm64 and x64" >&2
  exit 1
fi
# each package of the bundle carries its own processor's myna.exe; a build shell with GOARCH set gives both the same one
bundle=Myna-$v-windows.msixbundle
sha "$bundle" >/dev/null
for a in amd64 arm64; do
  want=$([[ $a == amd64 ]] && echo x86-64 || echo Aarch64)
  if ! unzip -p "$dir/$bundle" "myna-$a.msix" > "$inst/$a.msix" || ! unzip -p "$inst/$a.msix" myna.exe > "$inst/$a.exe"; then
    echo "$bundle has no myna-$a.msix holding myna.exe" >&2
    exit 1
  fi
  kind=$(file -b "$inst/$a.exe")
  if [[ $kind != *"$want"* ]]; then
    echo "the $a package of $bundle holds a myna.exe for another processor ($kind); build it in a shell without GOARCH" >&2
    exit 1
  fi
done
pending+=("$dir/manifest.json")
(cd "$dir" && wails3 updater manifest -version "$v" -key "$key" \
  -url-prefix "https://github.com/ciranda-dev/myna/releases/download/v$v" -output manifest.json "${updates[@]}")
wails3 updater verify -manifest "$dir/manifest.json" -publickey "$root/internal/app/update.pub"
# the app matches its own platform and processor; an entry with no arch serves both Macs
entries=$(jq -r '.artifacts[] | "\(.url | split("/") | last) \(.platform) \(.arch // "")"' "$dir/manifest.json" | sort)
expected=$(printf '%s\n' "Myna-$v-linux-aarch64.AppImage linux arm64" "Myna-$v-linux-x86_64.AppImage linux amd64" \
  "Myna-$v-macos-universal.zip darwin " "Myna-$v-windows-arm64.zip windows arm64" "Myna-$v-windows-x64.zip windows amd64" | sort)
if [[ $entries != "$expected" ]]; then
  printf 'manifest.json does not give each file its platform and processor:\n%s\n' "$entries" >&2
  exit 1
fi
pending=()

# each file is written beside the old one and moved in only when every line release.sh writes is there: sed changes
# nothing silently when a line no longer looks as expected, and a version or checksum left behind breaks every install
edit() {
  local f=$1
  shift
  pending+=("$f.new")
  sed -E "$@" "$f" > "$f.new"
}
today=$(date -u +%F)

cask=$here/homebrew/Casks/myna.rb
edit "$cask" \
  -e "s/^  version \".*\"/  version \"$v\"/" \
  -e "s/^  sha256 .*/  sha256 \"$mac\"/"

manifests=("$here"/winget/Ciranda.Myna*.yaml)
for f in "${manifests[@]}"; do
  edit "$f" \
    -e "s/^PackageVersion: .*/PackageVersion: $v/" \
    -e "s#/download/v[^/]+/Myna-[^/]+-windows-installer\.exe#/download/v$v/Myna-$v-windows-installer.exe#" \
    -e "s/^  InstallerSha256: .*/  InstallerSha256: $(tr a-f A-F <<< "$win")/" \
    -e "s#/releases/tag/v.*#/releases/tag/v$v#" \
    -e "s/^ReleaseDate: .*/ReleaseDate: $today/"
done

ok=1
grep -qx "  version \"$v\"" "$cask.new" && grep -qx "  sha256 \"$mac\"" "$cask.new" || ok=
for f in "${manifests[@]}"; do
  grep -qx "PackageVersion: $v" "$f.new" || ok=
done
f=$here/winget/Ciranda.Myna.installer.yaml.new
[[ $(grep -cx "  InstallerSha256: $(tr a-f A-F <<< "$win")" "$f") == 2 &&
  $(grep -cx "  InstallerUrl: https://github.com/ciranda-dev/myna/releases/download/v$v/Myna-$v-windows-installer.exe" "$f") == 2 &&
  $(grep -cx "ReleaseDate: $today" "$f") == 1 ]] || ok=
grep -qx "ReleaseNotesUrl: https://github.com/ciranda-dev/myna/releases/tag/v$v" \
  "$here/winget/Ciranda.Myna.locale.en-US.yaml.new" || ok=
if [[ ! $ok ]]; then
  echo "the cask or the winget manifests no longer have the lines release.sh writes; nothing was changed, update them by hand" >&2
  exit 1
fi
for f in "$cask" "${manifests[@]}"; do
  mv "$f.new" "$f"
done
pending=()
