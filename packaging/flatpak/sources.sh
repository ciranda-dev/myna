#!/bin/sh
# Writes generated/, the sources flatpak-builder downloads to build Myna with no network: Myna's Go modules, the wails3
# command (it writes the window's bindings) with its own modules, and the window's npm packages. Run it whenever go.mod,
# go.sum or frontend/package-lock.json change, then commit generated/. Needs Go, Python 3 and:
#   go install github.com/dennwc/flatpak-go-mod@latest
#   pipx install "git+https://github.com/flatpak/flatpak-builder-tools.git#subdirectory=node"
set -eu
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
gen=$here/generated
# flatpak-node-generator's README says to run it with no node_modules
[ ! -e "$root/frontend/node_modules" ] || { echo "sources.sh: remove frontend/node_modules first" >&2; exit 1; }
# flatpak-go-mod runs go mod vendor in the module and then removes vendor/
[ ! -e "$root/vendor" ] || { echo "sources.sh: remove vendor first" >&2; exit 1; }
for t in go python3 flatpak-go-mod flatpak-node-generator; do
  command -v $t >/dev/null || { echo "sources.sh: $t is missing" >&2; exit 1; }
done
rm -rf "$gen"
mkdir -p "$gen/myna" "$gen/wails3"

(cd "$root" && flatpak-go-mod -json -out "$gen/myna" .)
mv "$gen/myna/go.mod.json" "$gen/myna/sources.json"

wails=$(cd "$root" && go list -m -f '{{.Path}}@{{.Version}}' github.com/wailsapp/wails/v3)
(cd "$root" && go mod download -json "$wails") > "$gen/wails3/download.json"
# flatpak-go-mod runs go mod vendor in the module, and the module cache is read-only
tmp=$(mktemp -d)
trap 'chmod -R u+w "$tmp"; rm -rf "$tmp"' EXIT INT TERM
dir=$(cd "$root" && go list -m -f '{{.Dir}}' github.com/wailsapp/wails/v3)
[ -d "$dir" ] || { echo "sources.sh: no folder for $wails" >&2; exit 1; }
cp -R "$dir/." "$tmp"
chmod -R u+w "$tmp"
(cd "$tmp" && flatpak-go-mod -json -out "$gen/wails3" .)
python3 - "$gen/wails3" "$wails" <<'EOF'
import hashlib, json, sys
out, wails = sys.argv[1], sys.argv[2]
path, version = wails.split("@")
zip_path = json.load(open(f"{out}/download.json"))["Zip"]
sources = json.load(open(f"{out}/go.mod.json"))
module = {"type": "archive", "url": f"https://proxy.golang.org/{path}/@v/{version}.zip",
          "sha256": hashlib.sha256(open(zip_path, "rb").read()).hexdigest(),
          "strip-components": path.count("/") + 1}
with open(f"{out}/sources.json", "w") as f:
    json.dump([module] + sources, f, indent=2)
    f.write("\n")
EOF
rm "$gen/wails3/download.json" "$gen/wails3/go.mod.json"

# flatpak-builder reads a sources file's paths from the manifest's folder, not the file's
python3 - "$gen" <<'EOF'
import json, sys
for m in ("myna", "wails3"):
    p = f"{sys.argv[1]}/{m}/sources.json"
    sources = json.load(open(p))
    found = [s for s in sources if s.get("path") == "modules.txt"]
    if len(found) != 1:
        sys.exit(f"sources.sh: {p} has {len(found)} modules.txt entries")
    found[0]["path"] = f"generated/{m}/modules.txt"
    with open(p, "w") as f:
        json.dump(sources, f, indent=2)
        f.write("\n")
EOF

flatpak-node-generator npm "$root/frontend/package-lock.json" -o "$gen/node-sources.json"
