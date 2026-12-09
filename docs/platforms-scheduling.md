# Who publishes at the scheduled time

Where a platform's posting API takes a publish time, Myna hands the time to the platform, and the post goes out with Myna and the computer off. Where it does not, Myna sends the post at the time, so Myna (its window or `myna serve`) must be running then. Checked against each platform's official docs on 2026-12-09.

| Platform | Publish time in the posting API | Who publishes |
|---|---|---|
| YouTube | Yes: `status.publishAt`, with the video private until then ([videos](https://developers.google.com/youtube/v3/docs/videos)) | YouTube |
| Facebook Pages | Yes: `scheduled_publish_time`, at least 10 minutes ahead; Reels up to 29 days ([Reels publishing](https://developers.facebook.com/docs/video-api/guides/reels-publishing)); Stories have none | Facebook for posts 1 hour to 28 days ahead (Myna hands a later one over once it fits, and sends one due within the hour itself); Stories by Myna |
| Instagram | No: `media_publish` takes only the container id ([content publishing](https://developers.facebook.com/docs/instagram-platform/content-publishing/)) | Myna |
| TikTok | No: Direct Post and the inbox upload have no time field ([Direct Post](https://developers.tiktok.com/docs/en/content-posting-api-reference-direct-post)) | Myna |
| LinkedIn and LinkedIn Pages | No: the Posts API creates only `PUBLISHED` posts ([Posts API](https://learn.microsoft.com/en-us/linkedin/marketing/community-management/shares/posts-api)) | Myna |
| Bluesky | No: `createdAt` is only the record's date; the post is live when `createRecord` returns ([creating a post](https://docs.bsky.app/docs/tutorials/creating-a-post)) | Myna |
| X | No: `POST /2/tweets` publishes at once ([create post](https://docs.x.com/x-api/posts/create-post)); only the X Ads API schedules, with ads access approved by X ([scheduled Tweets](https://docs.x.com/x-ads-api/creatives)) | Myna |

When you pick a time, the window says which one applies, for example "YouTube will publish it at ... even if Myna is closed" or "Myna must be open at ... to post it on TikTok", and what happens if Myna is closed then. For agents, `myna platforms schema` and the MCP tool `get_platform_rules` give each platform's `schedule` (`native`, `app` or `none`) and a `scheduling` sentence.
