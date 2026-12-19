// SPDX-License-Identifier: AGPL-3.0-only

import type { Account, Length, Plan, PlatformInfo, Preview } from "@bindings/models";
import type { CreatorState, Draft, Issue } from "@/lib/compose";
import { Avatar } from "@/ui/Avatar";
import { Icon, PlatformIcon } from "@/ui/icons";
import { Tab, TabList } from "@/ui/Tabs";
import { DestPanel } from "@/screens/compose/DestPanel";
import { AccountChips } from "@/screens/compose/AccountChips";
import { mediaProblem } from "@/lib/fit";
import { useT } from "@/i18n/index";

interface Props {
  draft: Draft;
  update: (fn: (d: Draft) => Draft) => void;
  ctx: { accounts: Map<string, Account>; platforms: Map<string, PlatformInfo>; creators?: Record<string, CreatorState | undefined>; loadCreator?: (account: string) => void };
  plans: Record<string, Plan>;
  lengths: Record<string, Length | undefined>;
  planning?: boolean;
  issues: Issue[];
  setPreview: (acc: string, p: Preview | undefined) => void;
}

export function Destinations({ draft, update, ctx, plans, lengths, planning, issues, setPreview }: Props) {
  const t = useT();
  const active = draft.dests.includes(draft.active) ? draft.active : draft.dests[0];
  const toggle = (id: string) =>
    update((d) => {
      const on = d.dests.includes(id);
      const dests = on ? d.dests.filter((x) => x !== id) : [...d.dests, id];
      return { ...d, dests, active: on ? (d.active === id ? dests[0] ?? "" : d.active) : id };
    });
  return (
    <>
      <div className="sec">
        <h2>{t("compose.postTo")}</h2>
        <span className="small muted">{t("compose.oneTabPerAccount")}</span>
      </div>
      <AccountChips accounts={ctx.accounts} platforms={ctx.platforms} selected={draft.dests} toggle={toggle} why={(p) => mediaProblem(p, draft.media)} />
      {draft.dests.length ? (
        <>
          <TabList label={t("compose.accountsInPost")}>
            {draft.dests.map((id) => {
              const a = ctx.accounts.get(id);
              const p = ctx.platforms.get(a?.platform ?? "");
              const bad = issues.some((i) => i.account === id);
              const f = draft.follow[id];
              const fa = f?.to ? ctx.accounts.get(f.to) : undefined;
              return (
                <span className="tabset" key={id}>
                  <Tab selected={active === id} onSelect={() => update((d) => ({ ...d, active: id }))}>
                    <Avatar name={a?.name ?? "?"} id={id} photo={a?.photo} platform={a?.platform} platformName={p?.name} size={24} />
                    <span className="clip">{a?.name ?? t("compose.removedAccount")}</span>
                    {bad ? <span className="dot" title={t("compose.needsFix")} /> : draft.custom[id] ? <span className="dot c" title={t("compose.customized")} /> : null}
                  </Tab>
                  {fa ? (
                    <Tab
                      className="tab then"
                      selected={false}
                      title={t("compose.followUpAfter", { account: a?.name ?? "" })}
                      onSelect={() => {
                        update((d) => ({ ...d, active: id }));
                        requestAnimationFrame(() => document.getElementById("follow")?.scrollIntoView({ block: "nearest", behavior: "smooth" }));
                      }}
                    >
                      <Icon name="then" size={15} />
                      <PlatformIcon id={fa.platform} size={16} />
                      <span className="clip">{fa.name}</span>
                    </Tab>
                  ) : null}
                </span>
              );
            })}
          </TabList>
          {active ? <DestPanel key={active} account={active} draft={draft} update={update} ctx={ctx} plan={plans["t-" + active]} length={lengths["t-" + active]} planning={planning} setPreview={setPreview} /> : null}
        </>
      ) : (
        <div className="empty pick">
          <h2>{t("compose.pickWhere")}</h2>
          <p className="muted">{t("compose.pickWhereHelp")}</p>
        </div>
      )}
    </>
  );
}
