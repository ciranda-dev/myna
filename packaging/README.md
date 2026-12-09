# Packaging

The files package managers need to install Myna.

```
release.sh                  writes the version and SHA-256 of a release into the cask and the winget manifests
homebrew/Casks/myna.rb      the cask of the tap ciranda-dev/homebrew-tap
winget/                     the manifests of Ciranda.Myna for microsoft/winget-pkgs
linux/repo.sh               writes the APT and RPM repository served at pkg.ciranda.dev, in Docker
linux/build-repo.sh         what repo.sh runs inside the container
linux/Dockerfile            the image with dpkg-dev, apt-utils, gnupg, createrepo-c and rpm
linux/wrangler.jsonc        the Cloudflare Worker that serves pkg.ciranda.dev
linux/appimage.sh           builds the AppImage on Ubuntu 24.04, in Docker
linux/appimage.Dockerfile   the image appimage.sh builds in
flatpak/dev.ciranda.myna.yml    the Flatpak manifest for Flathub, built from the source of the tag v<version>
flatpak/generated/              the lists of Go modules, wails3's own modules and npm packages flatpak-builder downloads
flatpak/sources.sh              writes generated/ from go.mod, go.sum and frontend/package-lock.json
flatpak/screenshots/            the screenshots the metainfo shows, taken from the Flatpak
../snap/snapcraft.yaml      the snap myna-app for the Snap Store
```

The Flatpak's desktop data is the app's own: `build/linux/dev.ciranda.myna.metainfo.xml`, with `myna.desktop` and the
icons of `build/linux`, which the manifest installs under the app id.

## Release files

Every release has these files at `https://github.com/ciranda-dev/myna/releases/download/v<version>/`:

```
Myna-<version>-macos-universal.dmg
Myna-<version>-windows-installer.exe
Myna-<version>-windows.msixbundle
Myna-windows-certificate.cer
myna_<version>_amd64.deb
myna_<version>_arm64.deb
myna-<version>-1.x86_64.rpm
myna-<version>-1.aarch64.rpm
Myna-<version>-linux-x86_64.AppImage
Myna-<version>-linux-aarch64.AppImage
Myna-<version>-macos-universal.zip          the app's own update files (below)
Myna-<version>-windows-x64.zip
Myna-<version>-windows-arm64.zip
manifest.json
```

One file per system where the system allows it: the .dmg holds a Universal app (arm64 and x86_64 in one binary,
`lipo`), the installer carries both Windows builds and installs the one native to the machine (an ARM64 Windows gets
the ARM64 `myna.exe`, never the x64 one under emulation; the winget manifest lists it once per architecture, with
the same address and checksum), and the .msixbundle holds both MSIX packages, of which Windows
installs the one for its processor. Linux packages stay one per architecture. The builds come from the Wails tasks
(the macOS one as in "Sign and notarize the macOS build" below, `windows:package:universal`, `linux:create:deb`,
`linux:create:rpm`, and `linux:create:appimage` through `linux/appimage.sh`) and are renamed to these names: amd64 is
x64 for the Windows update files, x86_64 for the AppImage. `windows:package:universal` builds `bin/myna-amd64.exe` and
`bin/myna-arm64.exe` and puts both in `bin/myna-amd64_arm64-installer.exe` (makensis, on any system); with
`FORMAT=msix` it makes `bin/myna.msixbundle` instead (on Windows, where MakeAppx is). Run the .deb and .rpm
tasks with `GOARCH` set to the machine's (`GOARCH=$(go env GOARCH) wails3 task linux:create:deb` and
`GOARCH=$(go env GOARCH) wails3 task linux:create:rpm`): `nfpm.yaml` takes the package's architecture from it, and
without it every .deb and .rpm says amd64. The AppImage carries the libraries of the system it is built on and runs
only where they are at least as new, so build it with `packaging/linux/appimage.sh <folder>`, which runs
`linux:create:appimage` on Ubuntu 24.04, the oldest system with the GTK 4.14 that Wails needs, and names it already.
Build each Linux architecture on that architecture (on an Apple silicon Mac, appimage.sh makes the aarch64 AppImage).
linuxdeploy is itself an AppImage and does not start under Docker's x86_64 emulation as it is: the 0.1.0 x86_64
AppImage was built on an Apple silicon Mac with a copy of linuxdeploy whose AppImage magic bytes (offset 8 to 10) are
zeroed, so the emulator runs it, and `APPIMAGE_EXTRACT_AND_RUN=1`; an x86_64 Linux machine needs neither.
The .dmg holds `myna.app`, which the cask installs as `Myna.app`; its `Contents/MacOS/myna` is both the app and the command. The installer is the
NSIS one of `build/windows/nsis`, built for the person who installs (`INSTALL_SCOPE=user`, the default of
`build/windows/Taskfile.yml`: `%LocalAppData%\Programs\Myna`, no administrator prompt, uninstall key `CirandaMyna`),
so Myna can update itself, and the version in `build/config.yml` must be the release's: it is the version Windows lists.
Next to `myna.exe` it installs `myna.com` (`cmd/console`, built by `windows:build` with each `myna.exe`): `myna.exe` is a
window program, which PowerShell and cmd do not wait for, so its output would be lost; for `myna` they run `myna.com`
first (PATHEXT), a console program that runs `myna.exe` in the same console and gives back its exit code. Updates
replace `myna.exe` only: `myna.com` does not change with the commands, as `myna.exe` tells a command from the window.
The package managers use the .dmg, the installer, the .deb and the .rpm; the Download page of myna.ciranda.dev offers
every file. The .dmg is signed and notarized (below). The Windows installer is not signed yet: Windows warns on the
first run.

## Sign the MSIX

Windows installs only signed MSIX packages. The bundle is built in Windows (`wails3 task windows:package:universal
FORMAT=msix`, which needs MakeAppx: `wails3 task install:msix:tools`): it makes the amd64 and arm64 packages with
`wails3 tool msix` and puts them in one bundle with `MakeAppx bundle`, versioned as `build/windows/info.json`. Build it in
a shell without `GOARCH`: Task keeps an inherited `GOARCH` over each build's own, and both packages would hold the same
`myna.exe` (release.sh refuses such a bundle). The bundle is
signed with Ciranda's self-signed code-signing certificate, the way Capy signs its MSIX: its subject, `CN=Ciranda`, is
the `Publisher` of `build/windows/msix/template.xml`, and it is valid until 2036. Never make another one: a package
signed by another certificate is another publisher, which Windows treats as another app. The PFX and its password stay
out of every repository. `wails3 tool sign` signs a single .msix on any system but not a bundle (Wails 3.1's portable
signer refuses bundles), so sign the bundle on Windows with SignTool from the Windows SDK, which signs the bundle and
the packages in it. Import the PFX once into the signing account's store (the password is asked in a prompt, so it
stays out of the shell's history, and the key cannot be exported again), then sign by the certificate's thumbprint:

```powershell
Import-PfxCertificate -FilePath <myna-windows.pfx> -CertStoreLocation Cert:\CurrentUser\My -Password (Read-Host -AsSecureString)
signtool sign /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 /sha1 <thumbprint> Myna-<version>-windows.msixbundle
```

`Myna-windows-certificate.cer` is the certificate's public part, the same file in every release. A person installs it
once (open it, Install Certificate, Local Machine, the Trusted People store), then opens the .msixbundle and chooses
Install: Windows installs the package for its processor. To update, they install the new .msixbundle over the old one.
The MSIX installs Myna for that person only and does not put `myna` on the PATH, so the package managers keep using the
installer.

## Sign and notarize the macOS build

The .dmg holds a Universal app signed with the Developer ID `Developer ID Application: Daniel de Souza Neris (M494JACH7C)` with
the hardened runtime and `build/darwin/entitlements.plist` (the production entitlements of `wails3 setup entitlements`),
notarized by Apple and stapled; the .dmg itself is signed, notarized and stapled too. Myna is not sandboxed, so the
hardened runtime runs with no exception (that file's `network.client` only counts under the App Sandbox). The
identity is in the release Mac's login keychain and the notary credentials in its notarytool profile `capy-notary`;
neither is ever exported. Two certificates can carry that name (codesign then stops with "ambiguous"), so sign with
the SHA-1 of the newest valid one: `security find-identity -v -p codesigning` lists the valid ones, and this prints
each one's SHA-1 and start date:

```sh
security find-certificate -a -Z -p -c "Developer ID Application: Daniel de Souza Neris (M494JACH7C)" |
  awk '/^SHA-1/ {print $3} /BEGIN CERT/ {pem = ""} {pem = pem $0 "\n"}
       /END CERT/ {printf "%s", pem | "openssl x509 -noout -startdate"; close("openssl x509 -noout -startdate")}'
```

On that Mac:

```sh
id=<SHA-1 of the newest Developer ID Application identity>
wails3 task darwin:package:universal
lipo -archs bin/myna.app/Contents/MacOS/myna     # x86_64 arm64
wails3 tool sign --input bin/myna.app --identity "$id" --entitlements build/darwin/entitlements.plist \
  --notarize --keychain-profile capy-notary
wails3 task darwin:create:dmg
wails3 tool sign --input "$PWD/bin/myna.dmg" --identity "$id" --notarize --keychain-profile capy-notary
spctl -a -vv bin/myna.app        # accepted, source=Notarized Developer ID
spctl -a -t open --context context:primary-signature -vv bin/myna.dmg
mv bin/myna.dmg <folder>/Myna-<version>-macos-universal.dmg
```

`darwin:package:universal` builds the amd64 and arm64 binaries and joins them with `lipo` (Wails' `build:universal`).
`wails3 tool sign` is what `darwin:sign:notarize` runs; it is called directly because `wails3 task` passes no
arguments to it. The .dmg's path is absolute because it submits a disk image from the image's own folder, where a
relative path no longer points at it. Apple takes a few minutes per submission. `release.sh` refuses a .dmg that Gatekeeper does not
accept, or whose app does not hold both architectures.

## In-app updates

Myna updates itself with Wails' own updater (`pkg/updater`, its `endpoint` provider): once a day and from
Settings > About, it reads `https://github.com/ciranda-dev/myna/releases/latest/download/manifest.json`, downloads the
file for its system, checks its Ed25519 signature against the public key built into the app
(`internal/app/update.pub`), and restarts into it when no upload or send is under way. A file with a bad signature
is refused and nothing changes.

| Installed from | Updates | Update file |
|---|---|---|
| macOS .dmg, or the Homebrew cask (`auto_updates true`) | itself: the whole notarized `Myna.app` is replaced | `Myna-<version>-macos-universal.zip`, for both processors |
| Windows installer (per user) | itself: `myna.exe` is replaced by the one for its processor | `Myna-<version>-windows-<x64\|arm64>.zip` |
| AppImage | itself: the .AppImage file is replaced | `Myna-<version>-linux-<x86_64\|aarch64>.AppImage` |
| apt, dnf, snap, Flatpak | with the package manager; Settings > About shows the command | none |
| MSIX | with the new .msixbundle (Windows does not let a package replace itself) | none |

The private key was made once with `wails3 updater genkey` and is kept out of every repository, at
`~/.ciranda/myna-updater.key` (mode 0600) on the release Mac; `MYNA_UPDATER_KEY` points elsewhere. Back it up
with the other release keys: without it no installed Myna accepts another update, and a new key means a new
public key in the app, which only a new download brings. Never make another one.

For each release, `release.sh` makes the macOS .zip from the notarized .dmg (the same app,
`ditto -c -k --keepParent`), then signs the five update files into `manifest.json` with
`wails3 updater manifest -key` (Ed25519ph over each file's SHA-512) and checks it with `wails3 updater verify`
against `internal/app/update.pub`. `wails3 updater manifest` reads each file's system and processor from its name:
`universal` gives the macOS entry no processor, so Macs of both kinds take it. The Windows .zip files come from the
build: after `wails3 task windows:package:universal`, zip each executable of the installer alone, named `myna.exe`, as
`Myna-<version>-windows-<x64|arm64>.zip` (`bin/myna-amd64.exe` is x64), for example:

```sh
folder=<absolute path of the release folder>
for a in amd64 arm64; do
  t=$(mktemp -d) && cp bin/myna-$a.exe "$t/myna.exe"
  (cd "$t" && zip -X "$folder/Myna-<version>-windows-$([ $a = amd64 ] && echo x64 || echo arm64).zip" myna.exe)
  rm -r "$t"
done
```

`release.sh` checks that each holds `myna.exe` alone, built for its processor, that the installer carries these
same two `myna.exe`, and that `manifest.json` gives each file its platform and processor (the universal .zip none,
so both Macs take it). Upload `manifest.json` and the three
.zip files with the other release files. Until the repository is public the
manifest is not reachable, and Myna says it has the latest version. On Windows the updater replaces `myna.exe` only,
so Installed apps and `winget list` keep showing the version first installed; `winget upgrade` then installs the
running version again, which does no harm.

## Publish a release

With every release file in one folder:

1. Set the version in `build/config.yml` and in the other build files the Wails templates wrote it to (release.sh
   names any that still say another version and stops).
2. `packaging/release.sh <version> <folder>` (the version without a `v`) writes the version and the checksums into
   `homebrew/Casks/myna.rb` and `winget/*.yaml`, and signs the update files into `<folder>/manifest.json` (above).
   Run it on a Mac with `jq` and 7-Zip (`brew install jq sevenzip`): it stops unless Gatekeeper accepts the .dmg as
   notarized, and changes the cask and the manifests only when every line it writes is there.
3. Homebrew: copy `homebrew/Casks/myna.rb` to `Casks/myna.rb` in ciranda-dev/homebrew-tap. Check it first with
   `brew audit --cask --strict` from a tap (`brew audit` takes no file path); `--new` also downloads the files.
4. winget: submit the three files of `winget/` to microsoft/winget-pkgs as `manifests/c/Ciranda/Myna/<version>/`,
   with `wingetcreate submit packaging/winget` or a pull request. Check them first with
   `winget validate --manifest packaging/winget`.
5. Linux: `MYNA_GPG_KEY=<fingerprint> packaging/linux/repo.sh <folder> <site>` and publish `<site>` at
   https://pkg.ciranda.dev. The key is read from the keyring at `GNUPGHOME` (default `~/.gnupg`) and never
   changed; set `MYNA_GPG_PASSPHRASE_FILE` to a file with its passphrase when it has one. The site is written
   again from the packages in the folder, so keep the older .deb and .rpm files there to keep offering them.
   Publish it with `npx wrangler deploy -c packaging/linux/wrangler.jsonc --assets <site>`. The repository's key is
   one ed25519 key that never expires: keep it out of every repository and never make another, since every machine
   that installed Myna trusts only that one.

The site holds:

```
myna.asc, myna.gpg          the public key, armored and binary
myna.sources                the APT source (deb822, Signed-By /etc/apt/keyrings/myna.gpg)
myna.repo                   the dnf repository, with gpgcheck and repo_gpgcheck
dists/stable/               Release, InRelease, Release.gpg, main/binary-amd64 and main/binary-arm64
pool/main/m/myna/           the .deb files
rpm/                        the signed .rpm files, repodata/ and repodata/repomd.xml.asc
```

## Snap

`snap/snapcraft.yaml` builds the snap `myna-app` (the name `myna` belongs to another publisher), titled Myna, with
the app `myna` inside: the command is `myna-app.myna`, and `myna` once the store grants the alias. It is the Wails
Linux build (`linux:build`) with `EXTRA_TAGS=gtk3`, on base core24 with the `gnome` extension: the gnome-46-2404
runtime has WebKitGTK for GTK 3 (webkit2gtk-4.1), not webkitgtk-6.0, so the snap is GTK 3 where the .deb and .rpm are
GTK 4. The version is the one in `build/config.yml`. Build each architecture on that architecture, from the
repository folder, with Snapcraft (it builds in a LXD or Multipass instance):

```sh
snapcraft pack
```

The confinement is strict. Besides what the `gnome` extension plugs (desktop, desktop-legacy, gsettings, opengl,
wayland, x11: the window, notifications, links in the browser), the app plugs:

```
home                        the videos and pictures in your home folder, except names starting with a dot directly in it
network                     the platforms' APIs and Kolo's peer-to-peer sync
network-bind                the loopback listener of the logins and Kolo's UDP socket
password-manager-service    the system keyring (Secret Service): recovery words, logins, sync keys, the PIN lock's key
removable-media             videos on drives under /media and /mnt
unity7                      the tray icon (StatusNotifierItem)
single-instance-client      a second launch hands over to the running Myna, which shows its window
```

Its slot `single-instance` owns `dev.ciranda.myna.SingleInstance` on the session bus: Wails' one-window lock.
`password-manager-service` and `removable-media` are not connected by themselves. Without the first, Myna cannot
create or restore an account, keep a login or sync with your other devices. Until the store connects it
automatically, connect it once, and the second for videos on external drives:

```sh
sudo snap connect myna-app:password-manager-service
sudo snap connect myna-app:removable-media
```

The snap has its own `/tmp`, so `myna-app.myna` cannot read a file another program left in `/tmp`. Its data folder is
`~/snap/myna-app/common/Myna` (`MYNA_DATA` in `snapcraft.yaml`), the same for every revision.

Before the first upload to the store, two things the snap cannot do alone:

- The store must grant a snap declaration for the dbus plug `single-instance-client` (allow-connection and
  allow-auto-connection to the snap's own `single-instance` slot), asked on the Snapcraft forum's store-requests. snapd
  refuses every named dbus connection without it, so a second launch would not bring the window back. Ask for the
  auto-connection of `password-manager-service` and the alias `myna` in the same request.
- Wails 3.1.0 serves the tray menu at `/StatusNotifierMenu`, a path the `unity7` rules do not allow
  (`/StatusNotifierItem/menu` is), so the tray icon shows but its menu does not open in the snap.

Upload with `snapcraft upload --release=stable myna-app_<version>_<arch>.snap` for amd64 and arm64.

## Install

Homebrew loads a cask from a tap other than its own only once you trust it:

```sh
brew trust --cask ciranda-dev/tap/myna
brew install --cask ciranda-dev/tap/myna
```

```sh
sudo curl -fsSLo /etc/apt/keyrings/myna.gpg https://pkg.ciranda.dev/myna.gpg && sudo curl -fsSLo /etc/apt/sources.list.d/myna.sources https://pkg.ciranda.dev/myna.sources && sudo apt update && sudo apt install myna
```

```sh
sudo curl -fsSLo /etc/yum.repos.d/myna.repo https://pkg.ciranda.dev/myna.repo && sudo dnf install myna
```

```sh
winget install Ciranda.Myna
```

```sh
sudo snap install myna-app && sudo snap connect myna-app:password-manager-service
sudo snap alias myna-app.myna myna   # until the store grants the alias
```

## Flathub

The Flatpak is built from source with no network, as Flathub requires: the GNOME runtime (GTK 4 and WebKitGTK 6.0,
the stack Wails builds on Linux), the Go and Node.js SDK extensions, and the steps and flags of `wails3 task
linux:build`. When go.mod, go.sum or frontend/package-lock.json change, run `packaging/flatpak/sources.sh` (its first
lines say what it needs) and commit `generated/`.

For a release, before tagging, set `tag: v<version>` in `dev.ciranda.myna.yml` and add the release to the metainfo's
`<releases>` with its date (release.sh checks both). After tagging, add `commit:` under the tag, with
`git rev-parse v<version>^{commit}`, in the copy that goes to Flathub. Build and check it on Linux, with flatpak-builder and the Flathub remote:

```sh
cd packaging/flatpak
flatpak run --command=flathub-build org.flatpak.Builder --install dev.ciranda.myna.yml
flatpak run --command=flatpak-builder-lint org.flatpak.Builder manifest dev.ciranda.myna.yml
flatpak run --command=flatpak-builder-lint org.flatpak.Builder repo repo
flatpak run dev.ciranda.myna
```

To build the checkout instead of the tag, replace the manifest's `type: git` source (its three lines) with
`type: dir` and `path: ../..`.

What goes to flathub/flathub: a pull request against its `new-pr` branch, titled `Add dev.ciranda.myna`, with
`dev.ciranda.myna.yml` and `generated/` at the top of the repository. Once it is merged, Flathub creates
`github.com/flathub/dev.ciranda.myna`, where each new version is a pull request that changes the tag, the commit and
`generated/`. The app id is verified on the Flathub Developer Portal with a token at
`https://ciranda.dev/.well-known/org.flathub.VerifiedApps.txt`. Then:

```sh
flatpak install flathub dev.ciranda.myna
flatpak run dev.ciranda.myna
flatpak run --command=myna dev.ciranda.myna help
```

The Flatpak asks for:

| Permission | Why |
|---|---|
| `--socket=wayland`, `--socket=fallback-x11`, `--share=ipc`, `--device=dri` | The window, drawn by WebKitGTK with the GPU |
| `--share=network` | The platforms' APIs, the loopback listener on 127.0.0.1 the logins return to, and the peer-to-peer sync over UDP |
| `--talk-name=org.freedesktop.secrets` | The recovery words, keys and logins live in the Secret Service keyring (go-keyring) |
| `--talk-name=org.freedesktop.Notifications` | Notifications about posts (Wails talks to the notification service) |
| `--talk-name=org.kde.StatusNotifierWatcher`, `--own-name=org.kde.StatusNotifierItem-2-1` | The tray icon, the way back to Myna while it keeps running for scheduled posts after the window is closed; Wails names its item after its pid, 2 in the sandbox |
| `--filesystem=xdg-videos:ro`, `--filesystem=xdg-pictures:ro` | Files an agent passes by path to `myna`; the window's file pickers and drops go through the portals |

Keeping the computer awake while posts are pending goes through the Inhibit portal in the Flatpak, and links open
through the OpenURI portal.
