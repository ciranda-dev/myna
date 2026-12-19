// SPDX-License-Identifier: AGPL-3.0-only

import * as PlatformService from "@bindings/platformservice";
import { errorToast } from "@/lib/errors";
import { kindsOff } from "@/lib/notifications";
import { usePref } from "@/lib/prefs";
import { Card, Item } from "@/ui/Bits";
import { Toggle } from "@/ui/Field";
import type { IconName } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { Hero } from "@/screens/settings/Settings";
import { useT, type Key } from "@/i18n/index";

const rows: [kind: string, icon: IconName, title: Key, desc: Key][] = [
  ["published", "check", "settings.notifyPublished", "settings.notifyPublishedDesc"],
  ["failed", "warn", "settings.notifyFailed", "settings.notifyFailedDesc"],
  ["followup", "then", "settings.notifyFollowup", "settings.notifyFollowupDesc"],
  ["expiring", "clock", "settings.notifyExpiring", "settings.notifyExpiringDesc"],
];

function Row({ kind, icon, title, desc }: { kind: string; icon: IconName; title: Key; desc: Key }) {
  const t = useT();
  const [off, setOff] = usePref("notify-off." + kind);
  const toast = useToast();
  return (
    <Item icon={icon} title={t(title)} desc={t(desc)}>
      <Toggle
        on={!off}
        label={t(title)}
        onChange={(on) => {
          setOff(!on);
          PlatformService.SetNotificationsOff(kindsOff()).catch((err) => toast(errorToast(err)));
        }}
      />
    </Item>
  );
}

export function Notifications() {
  const t = useT();
  return (
    <>
      <Hero eyebrow={t("settings.notifications")} title={t("settings.notifications")} lede={t("settings.notificationsLede")} />
      <Card title={t("settings.posts")}>
        <div className="rows">
          {rows.map(([kind, icon, title, desc]) => (
            <Row key={kind} kind={kind} icon={icon} title={title} desc={desc} />
          ))}
        </div>
      </Card>
    </>
  );
}
