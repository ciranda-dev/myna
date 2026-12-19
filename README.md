<h1 align="center">Myna</h1>

<p align="center">A social media app for your desktop. Post a video once and send it to YouTube, TikTok, LinkedIn, Instagram, Facebook, Bluesky and X, or let an AI agent do it for you.</p>

<p align="center">
  <img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-blue">
  <img alt="Status: early" src="https://img.shields.io/badge/status-early%20(v0)-orange">
  <img alt="macOS, Windows and Linux" src="https://img.shields.io/badge/macOS%20%C2%B7%20Windows%20%C2%B7%20Linux-lightgrey">
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/posts-dark.png">
    <img alt="Myna's All posts screen: every post, the accounts it went to, its status, and a search bar" src="docs/images/posts-light.png" width="820">
  </picture>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/search-dark.png">
    <img alt="Searching posts: the match is highlighted in the title and in the description" src="docs/images/search-light.png" width="400">
  </picture>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/languages-dark.png">
    <img alt="Settings, Appearance: Myna in English, Portuguese or Spanish" src="docs/images/languages-light.png" width="400">
  </picture>
</p>

## Why Myna

- **Your account is 24 words.** No email, no password. The words stay in your computer's keychain.
- **Nothing passes through a server of ours.** Your videos go straight from your computer to each platform and are never stored. You use your own developer keys.
- **Your devices sync with each other**, peer to peer and encrypted, over [Kolo](https://docs.kolo.ciranda.dev). Link a new device with a QR code or a link. When two of your devices cannot connect directly, Myna says why, and you can add a relay of your own ([docs/relay.md](docs/relay.md)).
- **Several accounts per platform**, scheduling per destination, batches, and follow-up posts that share a link on another network once a video is public.
- **A sync with the platforms** that finds posts you deleted or changed there, and brings in the videos already on your YouTube channel and X account.
- **Stats of every channel and video**: views, likes and comments, growth after the first hour, day, week and month, and watch time once you allow YouTube Analytics. Read straight from each platform, kept on your computer.
- **Agents are first class.** A command line and an MCP server ship inside the app. What an agent creates waits for your approval.
- **In English, Brazilian Portuguese and Spanish.** Myna follows your computer's language, or the one you pick in Settings, Appearance. The command line and MCP stay in English.

## Platforms

| Platform | What it posts | Who sends it at the scheduled time |
|---|---|---|
| YouTube | Video, with every field its API takes on upload | YouTube, so Myna can be closed |
| TikTok | Video, or a draft in your TikTok inbox | Myna |
| LinkedIn | Text with a video or up to 20 pictures, as a person or as a Page you administer | Myna |
| Instagram | A Reel, a Story or a carousel of up to 20 videos, on a Business or Creator account | Myna |
| Facebook | Videos, Reels, stories, up to 10 pictures or a link, on the Pages you manage | Facebook, so Myna can be closed (stories, and posts due within the hour or more than 28 days ahead: Myna, then Facebook) |
| Bluesky | Text with a video or up to 4 pictures | Myna |
| X | Text with a video or up to 4 pictures, on your own pay-per-use X developer credits | Myna |

"Myna sends it" means Myna, in its window or with `myna serve`, must be running at that time. Which platform APIs take a publish time, with links to their docs, is in [docs/platforms-scheduling.md](docs/platforms-scheduling.md). The steps to get each platform's developer keys (Bluesky takes an app password) are in the app, in Settings, Accounts. What each platform takes is in [docs/platforms.md](docs/platforms.md); limits and options are also in [docs/agents.md](docs/agents.md) and in `myna platforms schema`.

## Install

With your system's package manager:

```sh
# macOS (Homebrew asks you to trust a tap other than its own first)
brew trust --cask ciranda-dev/tap/myna
brew install --cask ciranda-dev/tap/myna

# Debian and Ubuntu
sudo curl -fsSLo /etc/apt/keyrings/myna.gpg https://pkg.ciranda.dev/myna.gpg && sudo curl -fsSLo /etc/apt/sources.list.d/myna.sources https://pkg.ciranda.dev/myna.sources && sudo apt update && sudo apt install myna

# Fedora
sudo curl -fsSLo /etc/yum.repos.d/myna.repo https://pkg.ciranda.dev/myna.repo && sudo dnf install myna
```

Updates come the same way (`brew upgrade --cask myna`, `sudo apt update && sudo apt upgrade`, `sudo dnf upgrade`). Or download the file for your system from [myna.ciranda.dev/download](https://myna.ciranda.dev/download/)
or the [releases](https://github.com/ciranda-dev/myna/releases):

| System | Package |
|---|---|
| macOS | One `.dmg` for Apple silicon and Intel, signed and notarized |
| Windows | One installer (NSIS) for x64 and ARM64, and an MSIX bundle |
| Linux | AppImage, `.deb` and `.rpm`. A Flatpak builds from `packaging/flatpak` ([packaging/README.md](packaging/README.md#flathub)) |

Installed from the `.dmg` (or Homebrew), the Windows installer or the AppImage, Myna updates itself: it checks once a day, checks each update's signature, and restarts into it when no upload or send is under way. With apt, dnf, snap or Flatpak, the package manager updates it, and Settings, About shows the command.

How each package is made and published is in [packaging/README.md](packaging/README.md). To build Myna yourself, see
[Build from source](#build-from-source).

## Use it with an AI agent

The command line and the MCP server are the same binary as the app:

```sh
myna help           # every command
myna --version      # the version of this Myna
myna mcp            # the MCP server on stdin and stdout
myna mcp install    # prints the line that registers it in Claude Code
```

`myna` is on your PATH once Myna is installed: the Windows installer and the `.deb` and `.rpm` put it there, and the Mac app and the AppImage offer it on the first run (or later with Install in Settings, Agents). The Flatpak keeps it in its sandbox: run it as `flatpak run --command=myna dev.ciranda.myna`. `myna doctor` says whether it is there, or in the Flatpak how to call it. Then register it in Claude Code:

```sh
claude mcp add myna -- /Applications/Myna.app/Contents/MacOS/myna mcp
```

An agent can read accounts and platform rules, check and create posts and batches, follow them, retry and cancel. It can never read your keys, tokens or the 24 words, change developer keys, connect or remove accounts, or change settings. A post an agent creates waits for your approval in the window, unless you turned on "agents may publish" for that account.

The paths for Windows and Linux, the lines that put `myna` on your PATH yourself, other MCP clients, every command and tool, error codes and examples are in [docs/agents.md](docs/agents.md). A Claude Code skill is in [skills/myna](skills/myna).

## From the command line

```sh
myna validate launch.mp4 --title "We launched" --to "youtube:Studio One" --to tiktok --to instagram
myna post create launch.mp4 --title "We launched" --to "youtube:Studio One" --to tiktok --to instagram \
  --at 2026-12-24T18:00:00+04:00 --idempotency-key launch-2026-12-24
myna posts wait ID
```

Every command takes `--json` for a stable answer, and exits with a code that says what happened.

## Build from source

```sh
wails3 dev        # development, with live reload
wails3 package    # the app bundle in bin/
go test ./...
```

You need Go, Node.js and the Wails 3 CLI (`go install github.com/wailsapp/wails/v3/cmd/wails3@latest`). [CONTRIBUTING.md](CONTRIBUTING.md) has the rest, and [STRUCTURE.md](STRUCTURE.md) says where the code lives.

## Network

Myna syncs your devices over the public Kolo network by default. `MYNA_BOOTSTRAP=host:port,host:port` uses your own entry nodes instead (and only them); `MYNA_LOCAL=1` keeps everything on 127.0.0.1, where the first Myna started runs the entry node on port 7462.

## Project

| | |
|---|---|
| [docs/agents.md](docs/agents.md) | The guide for agents: CLI, MCP, errors, examples |
| [docs/platforms.md](docs/platforms.md) | What each platform takes, its limits, scheduling and follow-ups |
| [docs/platforms-scheduling.md](docs/platforms-scheduling.md) | Who publishes at the scheduled time, per platform |
| [CHANGELOG.md](CHANGELOG.md) | What changed |
| [CONTRIBUTING.md](CONTRIBUTING.md) | How to build, test and send a pull request |
| [SECURITY.md](SECURITY.md) | How to report a vulnerability, privately |
| [SUPPORT.md](SUPPORT.md) | Questions, bugs and feature requests |
| [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) | How we treat each other |

Built by [Ciranda](https://ciranda.dev) on [Kolo](https://kolo.ciranda.dev), with [Wails 3](https://wails.io) (Go and React).

## Help

For help or a question, write to support@ciranda.dev. For a bug or an idea, open an issue. For a security problem, see [SECURITY.md](SECURITY.md).

## License

[AGPL-3.0-only](LICENSE). The interface uses the Nunito font (SIL Open Font License 1.1, in `frontend/public/fonts/OFL.txt`), bundled with the app so it makes no network request. The Capy and Myna names and logos are Ciranda's ([TRADEMARKS.md](TRADEMARKS.md)): a fork must use its own. Contributions are accepted under the [CLA](CLA.md).
