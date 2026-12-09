---
name: myna
description: Publish and schedule videos on the owner's YouTube, TikTok, LinkedIn, Instagram, Facebook Pages, Bluesky and X accounts through Myna (the myna CLI or its MCP tools). Use when the user asks to publish, post, upload, schedule or cross-post a video, to post a YouTube link on LinkedIn, to import a batch of videos from a folder, or to check, wait for, retry or cancel posts in Myna, or to read how many views, likes and comments each video and channel got.
---

# Myna

Myna runs on the owner's computer and posts with the owner's accounts. Use the MCP tools when they are available
(`list_accounts`, `create_post`...), otherwise the `myna` command with `--json`. Full reference: docs/agents.md
in the Myna repository, or the MCP resource `myna://guide`.

## Steps

1. `myna accounts list --json`: pick the destinations the user named, written `platform:account`. If an account
   has `status: needsReconnect`, stop and tell the user to reconnect it in Myna's window, with its `reason` when it has one.
2. `myna platforms schema <platform> --json` for each platform: limits, options and how it schedules.
3. Write the title, description and tags for each platform (below), then
   `myna validate ... --json` until `valid` is true. Fix every problem it lists, all at once.
4. If there is a time, `myna schedule preview ... --json` and tell the user, in their time zone, when each
   destination goes out and whether Myna must be open then.
5. `myna post create ... --idempotency-key <unique> --json`. Exit 3 means it waits for the owner's approval:
   say so, and that they approve it in Myna's window (Posts, Awaiting approval).
6. `myna posts wait <id> --timeout 1800 --json` and report each destination's status, link or note.

## Stats

`myna stats --json` (MCP `get_stats`) gives each account's followers, views and videos and each published video's
views, likes and comments, most viewed first, with `growth` after 1h, 24h, 7d and 28d, a daily `history` and `tags`
adding videos up by tag; `--refresh` reads the platforms first. A number listed in an account's `missing` (code `stats_not_allowed`) needs
a permission the owner gives in Myna's window: say so, it is not an error.

## Writing per platform

- YouTube: title required, up to 100 characters, no < or >, the hook first. Description: two lines that stand
  alone, then details. A few specific tags (500 characters in all). Set `categoryId`, made for kids and
  altered or synthetic content truthfully.
- TikTok: option `mode` `post` (default) posts it and needs `privacy_level` (ask the owner who can view it; there is no
  default); `mode` `draft` only sends the video to the owner's TikTok inbox, where the caption is written, and `draft` is
  the end state. The caption is the description plus hashtags, up to 2200 characters.
- LinkedIn and LinkedIn Pages: up to 3000 characters; the first two lines must work alone in the feed. Tags become
  hashtags. One MP4 video (3 s to 30 min) or up to 20 JPEG or PNG pictures.
- Instagram: MP4 or MOV videos only, no pictures. `post_as` `reel` (default, one video, 3 s to 15 min, up to 300 MB),
  `story` (one video, 3 to 60 s, up to 100 MB, no caption) or `carousel` (2 to 20 videos). Caption up to 2200
  characters, 30 hashtags and 20 @ mentions. `share_to_feed` defaults to true (a Reel also in the feed).
- Facebook (Pages only, never a personal profile): option `type` `auto` (default: vertical 3 to 90 s posts as a Reel,
  else a video), `reel`, `video` or `story` (one video up to 60 s or one picture). Up to 10 pictures, or a link card
  as a follow-up.
- Bluesky: up to 300 characters with the hashtags, one MP4 video (up to 10 min, 300 MB) or up to 4 pictures. Write the
  alt text (`alt`, one line per picture). A good follow-up target: the link shows as a card.
- X: up to 280 characters with the hashtags (a link or bare domain counts 23, emoji and CJK count 2), one MP4 or MOV video (up to
  20 min and 512 MB without X Premium) or up to 4 pictures. Each post costs the owner X credits ($0.20 with a link): post there only when asked.

## Scheduling

- native (YouTube, Facebook): uploaded now, the platform publishes at the time even if Myna is closed. Myna hands a
  post to Facebook 1 hour to 28 days ahead (later ones wait in Myna until then); within the hour, and stories, Myna
  sends at the time.
- `myna posts reschedule ID --at TIME` (MCP `reschedule`) moves what has not gone out; `posts cancel` stops it.
- app (TikTok, LinkedIn, Instagram, Bluesky, X, Facebook stories): Myna sends it at the time, so Myna or `myna serve` must be running then.
- Times are RFC 3339 with an offset, at least a minute ahead.

## Follow-ups (YouTube, then LinkedIn with the link)

```sh
myna post create video.mp4 --to "youtube:Channel" --title "Title" \
  --follow-up "linkedin:Name=New video: {link}" --follow-delay 10 --idempotency-key <unique> --json
```

The follow-up goes out once the video is public. Variables: {link} {title} {account} {platform}.

## Batch from a folder

```sh
myna batch import <folder> --to "youtube:Channel" --json               # check every item first
myna batch import <folder> --to "youtube:Channel" --publish --name "Week 49" \
  --zone Asia/Dubai --times 18:00 --start 2026-12-02T00:00:00+04:00 --json
```

## Never

- Never approve a post (`myna approve`, MCP `approve`) unless the user explicitly asked you to; it only works
  when the owner allowed agents to approve.
- Never post to an account the user did not name, and never post again after an error without the same
  idempotency key.
- Never retry a destination whose note says "It may have been posted. Check the account." before the user checked.
- Never try to read keys, tokens or the 24 words, or to connect accounts: agents cannot, and the owner does it in
  the window.

## Exit codes

0 ok, 1 error, 2 usage, 3 needs approval, 4 not found, 5 account needs reconnect, 6 validation failed. Errors in
`--json` are `{"error": {"code", "message", "hint", "problems"}}`: follow `hint` and each problem's message.
