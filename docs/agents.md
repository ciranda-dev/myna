# Myna for agents

Myna publishes and schedules a video, a set of pictures or, on Instagram, a carousel of videos on several accounts:
YouTube, TikTok, LinkedIn, Instagram, Facebook Pages, Bluesky and X. It runs on the owner's computer, with the owner's accounts and developer keys. An agent (Claude
Code or any other) uses it through a command-line tool or an MCP server, both inside the app's own binary:

```sh
myna help                   # every command
myna mcp                    # the MCP server on stdin and stdout
myna mcp install            # prints the command that registers it in Claude Code
```

## Install the MCP server

The binary is inside the app. Where it is depends on how you installed Myna:

| System | The binary |
|---|---|
| macOS | `/Applications/Myna.app/Contents/MacOS/myna` |
| Windows | `%LOCALAPPDATA%\Programs\Myna\myna.exe`. In PowerShell and cmd, `myna` runs `myna.com` next to it, which waits for the command and gives back its output and exit code |
| Linux, `.deb` or `.rpm` | `/usr/bin/myna`, already on your PATH |
| Linux, AppImage | The `.AppImage` file itself |
| Linux, Flatpak | `/app/bin/myna` inside the sandbox, run from a terminal as `flatpak run --command=myna dev.ciranda.myna` |
| Linux, snap | `myna-app.myna`, already on your PATH (snapd's `/snap/bin`, or `/var/lib/snapd/snap/bin` on Fedora and Arch). It reads files in your home folder (except names starting with a dot directly in it), under `/media` and `/mnt` once `sudo snap connect myna-app:removable-media` is done, but not in `/tmp`: the snap has its own |

### Put myna on your PATH

Then `myna` works in any terminal, and every example here runs as written. Myna does it for you on every system but the Flatpak:

| System | How `myna` gets on your PATH |
|---|---|
| macOS | Homebrew's cask links it in Homebrew's `bin`. From the `.dmg`, on the first run Myna asks for your administrator's password to link `/usr/local/bin/myna` to the app. If you cancelled, use Install in Settings, Agents |
| Windows | The installer adds Myna's folder to your PATH and takes it out when you uninstall Myna; `myna` then runs `myna.com`, which works in PowerShell and cmd. The MSIX does not: install Myna with the installer to use `myna` from agents |
| Linux, `.deb` or `.rpm` | The package puts it in `/usr/bin` |
| Linux, Flatpak | It stays in the sandbox: use `flatpak run --command=myna dev.ciranda.myna` as the command, or the small `myna` script below |
| Linux, AppImage | On the first run Myna offers to link `~/.local/bin/myna` to the AppImage. If you said no, use Install in Settings, Agents. When `~/.local/bin` did not exist before, log out and in again so your terminals find it, or add `~/.local/bin` to your PATH where your system does not |
| Linux, snap | snapd puts `myna-app.myna` on the PATH of new terminals. Until the store grants the alias `myna`, run `sudo snap alias myna-app.myna myna` once to call it `myna`. When another snap named `myna` is installed, the name is taken: keep `myna-app.myna` |

`myna doctor` and Settings, Agents say whether it is there (the Flatpak cannot see your PATH, so its doctor gives the
`flatpak run` command instead). To do it yourself, once, then open a new terminal:

```sh
# macOS
sudo mkdir -p /usr/local/bin && sudo ln -sf /Applications/Myna.app/Contents/MacOS/myna /usr/local/bin/myna

# Linux, AppImage: keep the file where it stays, then link it
mkdir -p ~/Applications ~/.local/bin
mv ~/Downloads/Myna*.AppImage ~/Applications/Myna.AppImage
chmod +x ~/Applications/Myna.AppImage
ln -sf ~/Applications/Myna.AppImage ~/.local/bin/myna
# if myna is still not found, log out and in again, or add ~/.local/bin to your PATH

# Linux, Flatpak: a myna command that runs the one in the sandbox
mkdir -p ~/.local/bin
printf '#!/bin/sh\nexec flatpak run --command=myna dev.ciranda.myna "$@"\n' > ~/.local/bin/myna
chmod +x ~/.local/bin/myna
```

The Flatpak reads the files you pass by path from your Videos and Pictures folders. For a file anywhere else, give it
that folder once, read-only: `flatpak override --user --filesystem=/path/to/folder:ro dev.ciranda.myna`.

```powershell
# Windows, in PowerShell: Myna's folder on your own PATH (use your folder if you installed it elsewhere)
$dir = "$env:LOCALAPPDATA\Programs\Myna"
$path = (Get-Item HKCU:\Environment).GetValue("Path", "", "DoNotExpandEnvironmentNames")
if (($path -split ";") -notcontains $dir) { Set-ItemProperty HKCU:\Environment Path ((@($path -split ";" | Where-Object { $_ }) + $dir) -join ";") -Type ExpandString }
# then sign out and in again, so new terminals see it
```

### Register it

Call it by its path, or by `myna` once it is on your PATH. `myna mcp install` prints the exact line for the copy you
run, with the path quoted for your system, and changes nothing itself:

```sh
# macOS
claude mcp add myna -- /Applications/Myna.app/Contents/MacOS/myna mcp

# Linux (AppImage)
claude mcp add myna -- /home/me/Apps/Myna.AppImage mcp

# Linux (Flatpak)
claude mcp add myna -- flatpak run --command=myna dev.ciranda.myna mcp

# Linux (snap)
claude mcp add myna -- myna-app.myna mcp
```

```bat
:: Windows, in PowerShell or cmd
claude mcp add myna -- "C:\Users\me\AppData\Local\Programs\Myna\myna.exe" mcp
```

Add `--scope user` to have Myna in every project. Check it with `claude mcp list` and `myna doctor`.

Any other MCP client that starts a server over stdio takes the same two things, the binary as the command and
`mcp` as its only argument:

```json
{
  "mcpServers": {
    "myna": { "command": "/Applications/Myna.app/Contents/MacOS/myna", "args": ["mcp"] }
  }
}
```

The Flatpak has no binary outside its sandbox: use `"command": "flatpak"` with
`"args": ["run", "--command=myna", "dev.ciranda.myna", "mcp"]`.

On Windows, write each backslash of the path twice in JSON. Myna was called Arara: an MCP server registered as
`arara` points at the old binary, so remove it and add `myna`.

## How it runs

The commands and the MCP server talk to the running Myna through a private local channel (a Unix socket only
the owner can open, or a loopback port with a per-run token on Windows). When Myna is closed, a command starts
the same engine without a window for as long as it runs, then stops it. Only one Myna owns the data folder at a
time; opening the window takes over from a command or from `myna serve`.

`myna serve` keeps the engine running without a window. Use it on a machine or in a scheduler where the window
stays closed but app-side times (TikTok, LinkedIn) must go out.

## What an agent can and cannot do

An agent can read accounts and platform rules, check and create posts and batches, follow them, retry and cancel.

An agent can never read keys, tokens or the 24 recovery words, change developer keys, connect or remove accounts,
or change settings. Those stay in the window.

Posts made by an agent are created **awaiting approval**: nothing goes out until the owner approves them in the
window (Posts, Awaiting approval). The exception is an account where the owner turned on "agents may publish".
An agent may approve or reject only if the owner allowed it in Myna's settings; even then, approve only what the
owner asked you to.

Never:

- approve your own post unless the owner told you to;
- post to an account the owner did not name;
- create a post again after an error without the same `idempotencyKey` (you may post twice);
- retry a destination whose note says "It may have been posted. Check the account." before the owner checked;
- guess an option value: read it from `platforms schema` (MCP: `get_platform_rules`).

## The usual order

1. `myna accounts list` (MCP `list_accounts`): the destinations, written `platform:account`, such as
   `youtube:Studio One`. The account part is the name, the account ID or the channel ID; the platform alone works
   when it has one account. Check `status`: `needsReconnect` means the owner must reconnect it, and
   `reason`, when present, says why.
2. `myna platforms schema youtube` (MCP `get_platform_rules`): media kinds and file `types`, size, the most `pictures` in a post, the
   shortest and longest video (`minSeconds`, `maxSeconds`, 0 when Myna knows no limit), title and description limits (a
   limit with `weighted` counts as X does, `utf16` as TikTok does, `graphemes` as Bluesky does), forbidden characters, every option with its type, choices and default, and how it schedules.
3. `myna validate ...` (MCP `validate_post`) until it answers valid. It lists every problem at once, per
   destination.
4. `myna schedule preview ...` (MCP `preview_schedule`) to say when each destination goes out.
5. `myna post create ...` (MCP `create_post`) with an idempotency key.
6. Tell the owner the post waits for approval, then `myna posts wait ID` (MCP `wait_for_post`).

## Commands

| Command | What it does |
|---|---|
| `accounts list` | Connected accounts: platform, name, status, whether agents post without approval |
| `platforms schema [PLATFORM]` | Limits, options and scheduling of one platform or all |
| `validate [post flags]` | Every problem of a post, per destination, and how each goes out; creates nothing |
| `schedule preview [post flags]` | A sentence per destination on how its time works |
| `schedule preview --batch FILE` | The time of each item and destination of a batch |
| `post create [post flags]` | Creates the post |
| `batch create --file FILE` | Creates many posts at once from `{"name", "items", "schedule"}` |
| `batch import PATH --to DEST` | Reads a JSON file or a folder and shows each item; `--publish` creates the batch |
| `posts list [filters]` | Newest first; `--search --status --platform --account --batch --origin --approval --from --to --limit`. `--search TEXT` keeps the posts with every word in the title, description, tags, file names, account names or platforms, ignoring case and accents, like the search in Posts (MCP: `search`) |
| `posts get ID` | One post with each destination's status, progress, link, note and history |
| `posts wait ID [--timeout 600]` | Until every destination has finished, or the timeout; progress on stderr |
| `posts retry ID [--target T]` | Retries the failed destinations, or one |
| `posts cancel ID [--target T]` | Cancels what has not finished, or one destination |
| `posts reschedule ID --at TIME [--target T]` | Moves what has not gone out to a new time, or one destination |
| `stats [--refresh] [--account DEST]` | Numbers of every account and published video, growth, and totals by tag |
| `approve ID... [--send-now]`, `reject ID...` | Only when the owner lets agents approve (reject always works) |
| `agents` | Agents connected now and their recent calls |
| `doctor` | Is Myna running, are the accounts healthy, may agents approve, can this device reach the others and the relay, is `myna` on the PATH |
| `relay show` | The person's own relay, how it is doing on this device (`status` none, ok, warn or wait, and `text`), what a relay can see (`sees`), and every device's key for the relay's list |
| `relay set ADDRESS [KEY]` | Uses the person's kolo-relay (`host:port@key`, or the address and the key) on all their devices, only when the direct path fails ([relay.md](relay.md)); `bad_relay` when it is not one |
| `relay test [ADDRESS [KEY]]` | Checks that a relay answers with that key, the saved one by default: `{ok, status, text}`, exit 1 when it does not |
| `relay remove` | Stops using the relay on all the person's devices |
| `serve` | Keeps Myna running without a window |
| `update check` | Is there a new Myna; the open Myna also downloads it and checks its signature |
| `update install` | Installs the new Myna and restarts it, once no upload or send is under way (opens Myna if it is closed) |
| `version`, `--version` | The version of this Myna |
| `mcp`, `mcp install` | The MCP server; the command to register it |

Myna also lists the videos of each connected YouTube channel and X account (X: the posts with a video, the latest
3,200 the first time, then only new ones), every 6 hours and when the owner syncs, also the
ones it did not post, scheduled ones included. They are posts with origin `platform` (`posts list --origin
platform`): read only, their times count as taken when a batch picks its slots, and retrying, cancelling or
rescheduling one fails with code `read_only`.

`stats` gives the numbers Myna read last on this device (it reads at startup, every 6 hours (X with its sync, reading each post once for both), hourly
while a video is young, as soon as a sync finds a new video, and with `--refresh`, which first brings in the videos
of each YouTube channel that Myna does not know yet): each account's followers, total views and videos, and each published video's
views, likes, comments and reposts, the ones found on the channel included, most viewed first, with `growth` after
`1h`, `24h`, `7d` and `28d` when Myna read it then. `history` keeps the last reading of each day: 400 days for an
account, 90 for a video.
`tags` adds the videos up by the post's tags: tag each video with its kind (such as `recipe-a`) to compare kinds.
Each account lists the numbers it `gives` (`totalViews` when the platform counts the account's own views, as
YouTube does; `views` alone are the posts' views); a number that needs a permission the owner has not given is in `missing`
with code `stats_not_allowed`, which is not an error (YouTube watch time needs YouTube Analytics, allowed in the
window; TikTok needs `video.list` and `user.info.stats` added to the TikTok app, then allowed in the window; Bluesky counts no views; X counts views as impressions and reads only the posts of the
last 30 days, as X charges per post read; Facebook counts every reaction on feed posts as a like (likes only on Reels and videos) and gives views once `read_insights` is added to the Meta app and allowed in the window; Myna does not read LinkedIn and Instagram numbers yet). `problem` says why the last read of an account failed:
after a failed read Myna leaves the account for an hour, or as long as the platform asked, and `--refresh` does not read an
account the platform asked to wait. With `--refresh`, `sync` is what the sync before it found (its `skipped` accounts say
why) and `syncError` why it could not run.

Post flags:

| Flag | Meaning |
|---|---|
| `MEDIA...` or `--media PATH` | One video, or pictures |
| `--to platform:account` | A destination; repeat it or separate with commas. Its ID is the platform (`youtube`, then `youtube-2`) |
| `--title`, `--description`, `--description-file` | Shared by every destination |
| `--tags a,b`, `--tag a` | Tags without # |
| `--language en` | The language of the title and description |
| `--at 2026-12-24T18:00:00+04:00` | When it goes public, RFC 3339 with an offset. Empty: now |
| `--follow-up platform:account=TEXT` | A follow-up of the first destination (see Follow-ups) |
| `--follow-delay MINUTES` | Delay of the follow-ups |
| `--option DEST.KEY=VALUE` | A platform option; DEST is a destination ID or a platform: `youtube.privacyStatus=unlisted`. `true`/`false` are booleans, `[...]` is JSON |
| `--thumbnail PATH` | For every destination whose platform takes one |
| `--idempotency-key KEY` | The same key within 7 days returns the first post |
| `--file PATH` or `--file -` | A JSON post (below); the flags override it |

### JSON post

The same document for `--file`, for `batch create` items and for the MCP tools:

```json
{
  "media": ["/Users/me/Videos/launch.mp4"],
  "title": "We launched",
  "description": "What it does, in 60 seconds.",
  "tags": ["launch", "dev tools"],
  "language": "en",
  "scheduleAt": "2026-12-24T18:00:00+04:00",
  "thumbnail": "/Users/me/Videos/launch.png",
  "idempotencyKey": "launch-2026-12-24",
  "targets": [
    {"id": "youtube", "accountId": "youtube:Studio One", "options": {"privacyStatus": "public", "categoryId": "28"}},
    {"id": "tiktok", "accountId": "tiktok", "options": {"privacy_level": "SELF_ONLY"}},
    {"id": "linkedin", "accountId": "linkedin:Daniel", "after": "youtube", "delay": 10,
     "text": "New video: {title} {link}"}
  ]
}
```

Each target may also have its own `title`, `description` and `scheduleAt`. Unknown fields are refused, so a
typo shows instead of being ignored. Paths are absolute in JSON; the command line makes relative paths absolute.

## Output, errors and exit codes

Every command takes `--json` and then prints one JSON object on stdout. Its shape is stable (a test checks it).
Human output is the default. A failure prints `{"error": {...}}` with:

- `code`: a short machine code such as `invalid_post`, `not_found`, `approval_not_allowed`;
- `message`: the sentence for a person;
- `hint`: what to do about it;
- `problems`: for a post, each `{target, field, code, message}`; `items` for a batch.

| Exit | Meaning |
|---|---|
| 0 | Done |
| 1 | Error (see `code`), or a destination failed, or a wait timed out |
| 2 | Usage: a wrong command, flag or argument |
| 3 | Needs approval: the post was created and waits for the owner, or approving is not allowed |
| 4 | Not found |
| 5 | An account needs reconnecting by the owner |
| 6 | Validation failed: nothing was created |

`update check` and `update install` answer `{current, latest, state, progress, text, error, checkedAt, install}`:
`state` is `up-to-date`, `available`, `downloading`, `ready` (restart to update), `waiting` (the restart waits for
the uploads and sends under way, `text` says which) or `restarting`; `install` is `{kind, name, selfUpdate, command,
note}`. Myna updates itself where it was installed from a .dmg, the Homebrew cask, the Windows installer or an
AppImage; for apt, dnf, snap and Flatpak `install.command` is the command that updates it, and `update install` fails
with code `update_by_hand`. A failed download or a bad signature fails with `update_failed` and changes nothing.
With Myna closed, `update check` only looks; `update install` opens Myna and asks it.

`post create` answers `{post, awaitingApproval, next}`; `next` says what to do now. `posts wait` answers
`{post, settled, timedOut, next}`.

## Writing for each platform

Read the limits from `platforms schema`; they are the truth. In short:

- **YouTube**: the title is required, up to 100 characters, no `<` or `>`; put the hook first and the topic in
  words people search. The description (up to 5000 bytes) starts with one or two lines that stand alone in search,
  then links and chapters. Tags (option `tags`, or the shared `tags`) are up to 500 characters in all; use a
  few specific ones. Set `categoryId`, `selfDeclaredMadeForKids` and `containsSyntheticMedia` honestly.
- **TikTok**: option `mode` is `post` (the default: Myna posts it) or `draft` (the video goes to the owner's TikTok
  inbox and takes nothing else; status `draft` is the end for Myna). To post, `privacy_level` is required, has no
  default and must be one the account offers now: ask the owner, never guess. The caption is the description plus
  hashtags, up to 2200 characters as TikTok counts them (an emoji counts 2). Comments, Duet and Stitch stay off unless `allow_comment`, `allow_duet`,
  `allow_stitch` are true; `disclose` with `brand_organic` and/or `brand_content` marks promotional content
  (branded content cannot be `SELF_ONLY`); `is_aigc` labels AI-generated content. Until TikTok audits the owner's app,
  posts stay visible only to the owner.
- **LinkedIn** and **LinkedIn Pages**: text up to 3000 characters; tags become hashtags at the end. One MP4 video of
  3 seconds to 30 minutes, or up to 20 JPEG or PNG pictures. Write the first two lines for the
  feed (they show before "see more"), plain and specific; a link counts toward the length.
- **Instagram**: MP4 or MOV videos, sent from the owner's computer. `post_as` is `reel` (the default: one video, 3
  seconds to 15 minutes, up to 300 MB), `story` (one video, 3 to 60 seconds, up to 100 MB; a Story shows no caption) or
  `carousel` (2 to 20 videos in one post, in the order of `media`). A video in the feed is a Reel with
  `share_to_feed` (default true); `cover_ms` picks a Reel's cover frame. No photos: Instagram's API takes them only
  from a public web address, so `photo`, `photo_story` and `photo_carousel` are refused with that reason. The
  caption is the description plus hashtags, up to 2200 characters, 30 hashtags and 20 @ mentions; the first line
  shows before "more". Instagram limits posts made through apps in 24 hours (a carousel counts as one); at the limit
  Myna tries again an hour later. `platforms schema instagram` lists each kind's limits under `rules`.
- **Facebook** (Facebook Pages): posts to the Pages the owner manages; no app can post to a personal profile. The
  text is the description plus hashtags. Option `type`: `auto` (default: a vertical video of 3 to 90 seconds posts
  as a Reel, any other video as a video), `reel`, `video` or `story` (one video up to 60 seconds or one picture,
  shown for 24 hours). Up to 10 pictures (JPEG or PNG, up to 10 MB each) post together in the feed.
  A follow-up on Facebook posts the link, which Facebook shows as a card, and a Facebook post has a link other
  follow-ups can share. The sync finds posts deleted on Facebook. Reels are limited to 30 a day per Page.
- **Bluesky**: text up to 300 characters (graphemes: an emoji is 1), tags become hashtags at the end and
  count; links, hashtags and @handles become clickable. One MP4 video up to 10 minutes and 300 MB (the account's email
  verified, 25 videos a day), or up to 4 pictures. `alt` is the alt text, one line per picture in order; `langs` a
  language code; `label` marks adult content (`sexual`, `nudity`, `porn`, `graphic-media`). A follow-up on Bluesky
  shows the link as a card, and a Bluesky post has a link other follow-ups can share.
- **X**: text up to 280 characters with the hashtags (a link counts 23, also a bare domain such as example.com;
  Chinese, Japanese, Korean and emoji count 2; `myna validate` counts it the same way),
  one MP4 or MOV video (up to 20 minutes and 512 MB, 6 hours and 16 GB with X Premium) or up to 4 pictures (over 5 MB they are made smaller).
  `reply_settings` is `everyone` (default), `following`, `mentionedUsers`, `verified` or `subscribers`;
  `made_with_ai` and `paid_partnership` label the post. X charges the owner's developer account per call: about
  $0.015 a post and $0.20 a post with a link, so a follow-up on X costs $0.20; out of credits, posts fail with a
  plain sentence until the owner adds credits. A follow-up on X shows the link as a card; a follow-up text without
  `{link}` gets it at the end, counted in the 280.

Give a destination its own `title` or `description` when one platform needs other words.

## Scheduling

Each platform declares how it schedules (`schedule` in its rules):

- **native** (YouTube, Facebook): the platform holds the post and publishes it at the time, even if Myna is closed.
  Status `scheduled` until then. YouTube: Myna uploads the video at once as private with the time. Facebook: Myna
  sends it at once when the time is 1 hour to 28 days ahead, and it shows in Meta Business Suite's planner; a post due
  later waits in Myna until 28 days before its time (Myna must run once after that), and one due within the hour,
  or a story (Facebook cannot schedule stories), is sent by Myna at its time. Cancelling a post Facebook holds deletes
  it there. Publishing now, or rescheduling a feed post to 1 hour to 28 days ahead, changes it on Facebook; any other
  change (a video or Reel, or a feed post moved outside that range) deletes it there and sends it again, from the
  computer that made the post.
- **app** (TikTok, LinkedIn, Instagram, Bluesky, X, and Facebook stories): Myna sends it at the time, so Myna (the window or `myna serve`) must be running.
  A platform with `lateOk` sends it late when Myna opens; otherwise more than 2 hours late it is skipped.
- **none**: it cannot be scheduled; a time is refused.

Which platform APIs take a publish time, with links to their docs: [platforms-scheduling.md](platforms-scheduling.md).

A time must be at least a minute ahead. Use RFC 3339 with the owner's offset. Batches spread items with
`interval` (start, every N minutes), `daily` (times of day), `slots` (each account's weekly posting slots) or
`manual`, in an IANA zone.

## Example: a bot that posts to a Facebook Page

Each Page the owner connected is its own account, such as `facebook:Ciranda Labs`.

```sh
myna accounts list --json
myna platforms schema facebook --json
myna post create reel.mp4 --to "facebook:Ciranda Labs" --description "Five birds that pick locks" --tags birds \
  --at 2026-12-24T18:00:00+04:00 --idempotency-key birds-2026-12-24 --json
myna post create story.mp4 --to "facebook:Ciranda Labs" --option facebook.type=story --idempotency-key story-1 --json
myna posts list --platform facebook --status scheduled --json
myna posts reschedule ID --at 2026-12-25T18:00:00+04:00 --json
myna posts cancel ID --json
myna stats --account "facebook:Ciranda Labs" --refresh --json
```

The scheduled Reel shows in Meta Business Suite's planner and goes out even if Myna is closed. The MCP tools are the
same: `create_post`, `list_posts`, `reschedule`, `cancel` and `get_stats`.

## Follow-ups

A follow-up posts text on a text platform after another destination of the same post is public, plus `delay`
minutes: typically the new YouTube link on LinkedIn. Its `text` can use `{link}`, `{title}`, `{account}` and
`{platform}` of the followed post. The followed post must have a public link (a TikTok draft has none) and must
not stay private. A follow-up has no time of its own. If the followed post fails, the follow-up is `blocked`
and goes on its own once that one is retried and published.

## Approval

1. You create the post; it answers `awaitingApproval: true` (exit 3).
2. Tell the owner what you created and where; they approve it in the window.
3. `myna posts wait ID` follows it. While it waits for approval, a timeout exits 3.

If the owner allowed agents to approve and asked you to, `myna approve ID` (MCP `approve`). A time that has
already passed needs `--send-now`.

## Common errors

| Code | Fix |
|---|---|
| `unknown_account` | Use a `platform:account` from `accounts list`; the message lists them |
| `account_needs_reconnect` | Ask the owner to reconnect it in the window |
| `title_too_long`, `description_too_long`, `forbidden_characters` | Shorten or clean the text; limits are in the rules |
| `invalid_option` | Use a choice listed in the field's `options` |
| `time_too_soon`, `cannot_schedule` | A time at least a minute ahead; a platform with `schedule: none` posts now |
| `cannot_follow`, `parent_has_no_link` | Follow-ups go on text platforms, after a post with a public link |
| `approval_not_allowed` | The owner approves in the window |
| `quota_exceeded`, `rate_limited` | Wait; retry after the platform's limit resets |
| `disconnected` | The window took over or Myna quit: run the command again |

A destination's `note` is always a plain sentence on what happened and what to do; its `history` keeps the
platform's own answers.

## Examples

A video to YouTube, checked first, then created and followed:

```sh
myna validate launch.mp4 --to "youtube:Studio One" --title "We launched" --tags launch,devtools
myna post create launch.mp4 --to "youtube:Studio One" --title "We launched" \
  --description-file description.txt --tags launch,devtools --thumbnail cover.png \
  --option youtube.privacyStatus=public --at 2026-12-24T18:00:00+04:00 \
  --idempotency-key launch-2026-12-24 --json
myna posts wait 8c1f0a2e4b6d9e10 --timeout 1800
```

Publish on YouTube, then post the link on LinkedIn ten minutes after it is public:

```sh
myna post create launch.mp4 --to youtube --title "We launched" \
  --follow-up "linkedin:Daniel=We just launched. Watch it here: {link}" --follow-delay 10 \
  --idempotency-key launch-li
```

A batch from a folder of videos (each with an optional `<name>.json` beside it, or one `upload.json`), one a
day at 18:00 Dubai time, checked first:

```sh
myna batch import ~/Videos/week-49 --to "youtube:Studio One" --to tiktok
myna batch import ~/Videos/week-49 --to "youtube:Studio One" --to tiktok \
  --publish --name "Week 49" --zone Asia/Dubai --times 18:00 --start 2026-12-02T00:00:00+04:00
myna posts list --batch <batch id>
```

A JSON post from stdin:

```sh
myna post create --file - --json < post.json
```

A post by its words, the way the search in Posts finds it:

```sh
myna posts list --search "tallest tree" --platform youtube
```

Failed destinations:

```sh
myna posts list --status failed
myna posts get ID           # read each note, fix what it says
myna posts retry ID
```

## MCP

`myna mcp` speaks JSON-RPC over stdin and stdout, one message per line. It serves MCP 2026-07-28 (every request
carries `_meta` with `io.modelcontextprotocol/protocolVersion` and `clientCapabilities`; `server/discover`) and
the `initialize` handshake of 2025-11-25, 2025-06-18 and 2025-03-26.

Tools. Each takes the JSON post or the flags of its command above, has an input schema and carries the
`readOnlyHint`, `destructiveHint` and `idempotentHint` annotations:

| Tool | Command | What it does | Changes anything |
|---|---|---|---|
| `list_accounts` | `accounts list` | Connected accounts, their health and whether agents may post without approval | No |
| `get_platform_rules` | `platforms schema` | Limits, options and scheduling of a platform | No |
| `validate_post` | `validate` | Every problem of a post, per destination | No |
| `preview_schedule` | `schedule preview` | When and how each destination goes out | No |
| `create_post` | `post create` | Creates a post; it waits for approval | Yes |
| `create_batch` | `batch create` | Creates many posts at once, spread by a schedule | Yes |
| `import_batch` | `batch import` | Reads a file or folder; with `publish` it creates the batch | Only with `publish` |
| `list_posts` | `posts list` | Posts, newest first, with filters | No |
| `get_stats` | `stats` | Numbers of every account and video, growth and totals by tag | No |
| `get_post` | `posts get` | One post with each destination's status, link, note and history | No |
| `wait_for_post` | `posts wait` | Until every destination has finished, with progress notifications | No |
| `retry` | `posts retry` | Retries failed destinations | Yes |
| `cancel` | `posts cancel` | Stops what has not finished (destructive) | Yes |
| `reschedule` | `posts reschedule` | Moves what has not gone out to a new time | Yes |
| `approve` | `approve` | Approves posts, only when the owner allowed agents to | Yes |
| `reject` | `reject` | Rejects posts waiting for approval (destructive) | Yes |

A tool's answer is the same JSON as the command's `--json` (in `structuredContent` and as text). A failure is a result with `isError: true` whose text
gives the code, the message, every problem and what to do. `wait_for_post` sends `notifications/progress` when the
request has a `progressToken`.

Resources: `myna://guide` (the short guide) and `myna://platforms/<id>` (each platform's rules).
