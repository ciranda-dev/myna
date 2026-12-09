# Code layout

Myna is a Wails 3 app: Go in the root module, React and TypeScript in `frontend/`. The Wails tooling builds the
root package, so `main.go` stays at the root and everything else is under `internal/`, but for `cmd/console`, the
small Windows console program `myna.com`.

```
main.go               embeds frontend/dist and the icons, then calls app.Run
internal/app          the Wails services, every type the window sees, the engine, the platforms, the CLI and MCP
internal/media        what a file is: MP4 and MOV boxes, picture headers
internal/photo        profile photos cropped to a square
internal/secret       the system keychain, Touch ID and the concealed clipboard
internal/awake        keeping the computer awake while work is pending
internal/filelock     the lock that makes one Myna the owner of the data folder
internal/web          the HTTP client, rate limits and plain-English API errors
internal/oauth        PKCE and the loopback listener for the platforms' logins
internal/sync         the encrypted state replicated between a person's devices
cmd/console           myna.com, the Windows console program that runs myna.exe for a command in PowerShell and cmd
frontend              the window (Vite, React, TypeScript); its words are in frontend/src/i18n
build                 Wails build assets, icons and packaging
packaging             the Homebrew cask, the winget manifests, the APT and RPM repository and the Flatpak
snap                  snapcraft.yaml, the snap myna-app for the Snap Store
docs, skills          the guide and the Claude Code skill for agents
```

## internal/app

One package on purpose. Wails writes the bindings of a Go package to
`frontend/bindings/github.com/ciranda-dev/myna/internal/app/`, one file per service plus one `models.ts` for the
package's types. The window imports them as `@bindings/<service>` and `@bindings/models` (the alias is in
`frontend/vite.config.ts` and `frontend/tsconfig.json`), so every bound service and every type that reaches the
window stays here. A bound type defined in another package needs an alias here, as `Media` has.

- Services: `account.go` (AccountService), `platforms.go` (PlatformService), `posts.go` (PostService),
  `devices.go` (DeviceService; the person's own relay in `devices_relay.go`), `app.go` (AppService), `privacy.go`
  (PrivacyService: the privacy screen and Lock Myna; the PIN file, its tries and waits are in `lock.go`), `update.go`
  (UpdateService: Wails' updater, how this copy was installed, `myna update`; `update.pub` is the key updates are
  signed with). `run.go` starts the window and wires them.
- Engine: `schedule.go`, `batch.go`, `import.go`, `platformsync.go`, `checker.go`, `preview.go`.
- Platforms: `platform.go` and `conditions.go` (the interface and the schema each platform declares), then
  `youtube.go`, `tiktok.go`, `tiktok_post.go`, `linkedin.go`, `instagram.go`, `facebook.go`, `bluesky.go`, `x.go`.
- State: `store.go`, `replica.go`, `migrate.go`.
- Agents: `agent.go`, `cli.go`, `mcp.go`, `ipc.go`, `window_agents.go`. `testdata/cli-shapes.txt` pins
  the JSON they print (`go test ./internal/app -run TestJSONShapes -update`).
- Desktop: `tray.go`. Browser tests: `uitest.go` and `endpoints_uitest.go` (build tag `uitest`).
- Languages: `words.go` (`say`: the tray, notifications and the quit question in the window's language).

## Languages

The window speaks English, Brazilian Portuguese and Spanish; the CLI and MCP stay English. All words live in
`frontend/src/i18n`: `en/<area>.ts` is the source catalog (typed keys for `t()`), `pt-BR/` and `es/` translate it.
Go keeps speaking English, so its texts (schemas, problems, errors, post history, status lines) are translated in the
window by their English text: `go/en.ts` lists them, written by `go test ./internal/app -run TestWindowTexts -update`,
and `go/pt-BR.ts` and `go/es.ts` translate them, `{name}` standing for what changes. The window sends those words to
Go (`AppService.SetWords`) for what Go shows by itself. `frontend/test/i18n.test.ts` checks that every key is in all
three, none is unused and no word is left outside the catalogs.

## Rules

- A package under `internal/` other than `app` never imports `internal/app`.
- New code that the window does not see and that needs nothing from `internal/app` gets its own package.
- The version is `appVersion` in `internal/app/app.go`, written for each release with the build files (`packaging/release.sh` checks it); `-ldflags "-X github.com/ciranda-dev/myna/internal/app.appVersion=1.2.3"` overrides it.
