// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from "react";
import { Clipboard } from "@wailsio/runtime";
import * as PostService from "@bindings/postservice";
import * as PlatformService from "@bindings/platformservice";
import type { AgentInfo } from "@bindings/models";
import { useLoad } from "@/lib/load";
import { refreshAccounts, useLive } from "@/lib/live";
import { codeSentence, errorToast } from "@/lib/errors";
import { ago, shortPath, when } from "@/lib/format";
import { Avatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Card, Item, LoadError, Note, Skeleton, SkeletonRows, skelWidth } from "@/ui/Bits";
import { Toggle } from "@/ui/Field";
import { useToast } from "@/ui/Toast";
import { Hero } from "@/screens/settings/Settings";
import { Confirm } from "@/screens/posts/Dialogs";
import { useT, type Key } from "@/i18n/index";
import { rich } from "@/i18n/rich";

const did: Record<string, Key> = {
  "post.create": "settings.didPostCreate",
  "batch.create": "settings.didBatchCreate",
  "batch.import": "settings.didBatchImport",
  "post.validate": "settings.didPostValidate",
  "schedule.preview": "settings.didSchedulePreview",
  "posts.list": "settings.didPostsList",
  "post.get": "settings.didPostGet",
  "post.wait": "settings.didPostWait",
  "post.retry": "settings.didPostRetry",
  "post.cancel": "settings.didPostCancel",
  "post.reschedule": "settings.didPostReschedule",
  "post.approve": "settings.didPostApprove",
  "post.reject": "settings.didPostReject",
  "accounts.list": "settings.didAccountsList",
  "platform.rules": "settings.didPlatformRules",
  "agents.list": "settings.didAgentsList",
};

export function Agents() {
  const t = useT();
  const toast = useToast();
  const via = (origin: string) => (origin === "mcp" ? "MCP" : t("settings.commandLine"));
  const who = (a: { name: string; origin: string }) => a.name || (a.origin === "mcp" ? t("settings.anMcpClient") : "myna");
  const accounts = useLive((s) => s.accounts);
  const accountsLoading = useLive((s) => s.load.accounts === "loading");
  const platforms = useLive((s) => s.platforms);
  const { data: view, error, loading, reload: load } = useLoad(() => PostService.Agents(), []);
  const [revoke, setRevoke] = useState<AgentInfo | null>(null);
  const [shown, setShown] = useState(5);
  const [adding, setAdding] = useState(false);
  useEffect(() => {
    const timer = setInterval(load, 4000);
    return () => clearInterval(timer);
  }, [load]);
  const wait = loading || (view === undefined && !error);
  const line = (w: string) => (
    <span className="skel-line">
      <Skeleton w={w} h={14} />
    </span>
  );
  const names = new Map(platforms.map((p) => [p.id, p.name]));
  const copy = (text: string) => Clipboard.SetText(text).then(() => toast({ text: t("common.copied") }));
  const agents = (view?.agents ?? []).filter((a) => !a.you);
  const recent = (view?.activity ?? []).toReversed().slice(0, 20);
  const activity = recent.slice(0, shown);
  const anyAuto = accounts.some((a) => a.agentsMayPublish);
  const cl = view?.onPath;
  const install = async () => {
    setAdding(true);
    try {
      const done = await PostService.AddCommandLine();
      if (done.onPath) toast({ text: t("settings.cliInstalled") });
      else if (done.linked) toast({ text: t("settings.cliLinked") });
      load();
    } catch (err) {
      toast(errorToast(err));
    }
    setAdding(false);
  };
  return (
    <>
      <Hero eyebrow={t("settings.agents")} title={t("settings.agents")} lede={t("settings.agentsLede")} />
      <Card title={t("settings.connectAgent")} desc={t("settings.connectAgentDesc")}>
        <div className="field">
          <span className="lab">{t("settings.forClaudeCode")}</span>
          <div className="cmdline">
            {wait ? line("44%") : <span className="num" title={view?.command}>{view?.cli ? `claude mcp add myna -- ${shortPath(view.cli)} mcp` : "claude mcp add myna -- myna mcp"}</span>}
            <Button size="sm" icon="copy" onClick={() => copy(view?.command || "claude mcp add myna -- myna mcp")}>
              {t("common.copy")}
            </Button>
          </div>
        </div>
        <div className="field">
          <span className="lab">{t("settings.cliTool")}</span>
          <div className="cmdline">
            {wait ? line("22%") : <span className="num" title={view?.cli}>{view?.cli ? shortPath(view.cli) : "myna"}</span>}
            <Button size="sm" icon="copy" onClick={() => copy(view?.cli || "myna")}>
              {t("common.copy")}
            </Button>
          </div>
        </div>
        <div className="rows">
          <Item icon={cl?.onPath || cl?.flatpak || cl?.alias || cl?.taken ? "check" : "info"} title={t("settings.commandLine")} desc={wait ? <Skeleton w={260} h={13} /> : cl?.flatpak ? t("settings.cliFlatpak") : cl?.onPath ? t("settings.cliOnPath", { path: cl.path }) : cl?.linked ? t("settings.cliLinkedAt", { path: cl.path }) : cl?.canAdd ? (cl.path.startsWith("/usr/") ? t("settings.cliCanAddPassword", { path: cl.path }) : t("settings.cliCanAdd", { path: cl.path })) : cl?.alias ? t("settings.cliAlias", { alias: cl.alias }) : cl?.taken ? t("settings.cliTaken") : t("settings.cliNotOnPath")}>
            {!wait && cl?.canAdd && !cl.onPath && !cl.linked ? (
              <Button size="sm" busy={adding} disabled={adding} onClick={install}>
                {t("settings.install")}
              </Button>
            ) : null}
          </Item>
        </div>
        <span className="small muted">{t("settings.agentLocal")}</span>
      </Card>
      <Card title={t("settings.connectedAgents")}>
        {error && !view ? (
          <LoadError inline what={t("settings.theAgents")} onRetry={load} />
        ) : wait ? (
          <SkeletonRows
            count={1}
            label={t("settings.loadingAgents")}
            row={() => (
              <p className="skel-line">
                <Skeleton w="62%" h={15} />
              </p>
            )}
          />
        ) : agents.length ? (
          <div className="rows">
            {agents.map((a) => (
              <Item key={a.pid + a.since} icon="spark" title={who(a)} desc={[via(a.origin), t("settings.agentConnected", { when: ago(new Date(a.since)) }), t("settings.agentLastActive", { when: ago(new Date(a.lastSeen)) }), t("settings.requests", { count: a.calls })].join(" · ")}>
                <Button variant="ghost" className="danger-text" onClick={() => setRevoke(a)}>
                  {t("settings.revoke")}
                </Button>
              </Item>
            ))}
          </div>
        ) : (
          <p className="muted">{t("settings.noAgent")}</p>
        )}
      </Card>
      <Card title={t("settings.agentsMay")} desc={t("settings.agentsMayDesc")}>
        <div className="rows">
          <Item icon="check" title={t("settings.mayApprove")} desc={wait ? <Skeleton w={220} h={13} /> : view?.mayApprove ? <span className="warn">{t("settings.mayApproveOn")}</span> : t("settings.mayApproveOff")}>
            {wait ? <Skeleton w={52} h={30} r={15} /> : <Toggle
              on={!!view?.mayApprove}
              label={t("settings.mayApprove")}
              onChange={(on) =>
                PostService.SetAgentsMayApprove(on).then(
                  () => load(),
                  (err) => toast(errorToast(err)),
                )
              }
            />}
          </Item>
          {!accounts.length && accountsLoading
            ? [0, 1].map((i) => (
                <div className="item" key={i} aria-hidden="true">
                  <Skeleton w={44} h={44} circle />
                  <span className="t skel-lines">
                    <Skeleton w={skelWidth(i + 2, 0.5)} h={15} />
                    <Skeleton w={skelWidth(i, 0.7)} h={13} />
                  </span>
                  <Skeleton w={52} h={30} r={15} />
                </div>
              ))
            : null}
          {accounts.map((a) => (
            <Item key={a.id} tile={<Avatar name={a.name} id={a.id} photo={a.photo} platform={a.platform} platformName={names.get(a.platform)} size={44} />} title={a.name} desc={a.agentsMayPublish ? <span className="warn">{t("settings.mayPublishOn")}</span> : t("settings.mayPublishOff")}>
              <Toggle
                on={a.agentsMayPublish}
                label={t("settings.mayPublishTo", { name: a.name })}
                onChange={(on) =>
                  PlatformService.SetAgentsMayPublish(a.id, on).then(
                    () => refreshAccounts(),
                    (err) => toast(errorToast(err)),
                  )
                }
              />
            </Item>
          ))}
        </div>
        {anyAuto || view?.mayApprove ? (
          <Note tone="warn">{t("settings.autoWarn")}</Note>
        ) : null}
      </Card>
      <Card title={t("settings.recentActivity")}>
        {wait ? (
          <dl className="kv" aria-busy="true">
            {[0, 1, 2].map((i) => (
              <div className="kvrow" key={i}>
                <dt className="skel-line">
                  <Skeleton w={120} h={13} />
                </dt>
                <dd className="skel-line">
                  <Skeleton w={skelWidth(i + 1)} h={13} />
                </dd>
              </div>
            ))}
          </dl>
        ) : activity.length ? (
          <>
            <dl className="kv">
              {activity.map((a) => (
                <div className="kvrow" key={a.at + a.origin + a.name + a.method}>
                  <dt className="num">{when(new Date(a.at))}</dt>
                  <dd>
                    {did[a.method] ? t(did[a.method], { who: who(a) }) : t("settings.didOther", { who: who(a), method: a.method })}
                    {a.result !== "ok" ? <small className="bad">{t("settings.didNotWork", { reason: codeSentence(a.result) })}</small> : null}
                  </dd>
                </div>
              ))}
            </dl>
            {recent.length > shown ? (
              <div className="smore">
                <Button variant="ghost" icon="down" onClick={() => setShown(shown + 5)}>
                  {t("settings.showMore")}
                </Button>
              </div>
            ) : null}
            {(view?.activity?.length ?? 0) > recent.length ? (
              <p className="muted">
                {rich(t("settings.lastCalls", { count: 100, command: (cl?.onPath || !view?.cli ? "myna" : shortPath(view.cli)) + " agents" }), {
                  cmd: (s) => (
                    <span className="num" title={cl?.onPath ? undefined : view?.cli}>
                      {s}
                    </span>
                  ),
                })}
              </p>
            ) : null}
          </>
        ) : (
          <p className="muted">{t("settings.nothingYet")}</p>
        )}
      </Card>
      {revoke ? (
        <Confirm
          title={t("settings.revokeTitle", { name: who(revoke) })}
          keep={t("settings.keepIt")}
          go={t("settings.revoke")}
          danger
          onClose={() => setRevoke(null)}
          onGo={async () => {
            try {
              await PostService.Revoke(revoke.pid);
              toast({ text: t("settings.revoked") });
              load();
            } catch (err) {
              toast(errorToast(err));
            }
            setRevoke(null);
          }}
        >
          {t("settings.revokeBody")}
        </Confirm>
      ) : null}
    </>
  );
}
