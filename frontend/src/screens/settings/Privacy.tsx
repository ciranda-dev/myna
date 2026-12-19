// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from "react";
import * as PrivacyService from "@bindings/privacyservice";
import { savePrivacy, setLock, useGuard } from "@/lib/guard";
import { errorToast } from "@/lib/errors";
import { lockLine, lockModes, modeNames, type LockMode } from "@/lib/lock";
import { useNav } from "@/lib/route";
import { Button } from "@/ui/Button";
import { Card, Item, Note, Pill } from "@/ui/Bits";
import { Toggle } from "@/ui/Field";
import { useToast } from "@/ui/Toast";
import { Hero } from "@/screens/settings/Settings";
import { LockDialog, type LockGoal } from "@/screens/settings/LockDialog";
import { useT } from "@/i18n/index";
import { rich } from "@/i18n/rich";

const mac = navigator.userAgent.includes("Mac");
const win = navigator.userAgent.includes("Windows");

export function Privacy() {
  const t = useT();
  const toast = useToast();
  const { go } = useNav();
  const lock = useGuard((s) => s.lock);
  const privacy = useGuard((s) => s.privacy);
  const [goal, setGoal] = useState<LockGoal | null>(null);
  const fail = (err: unknown) => toast(errorToast(err));
  return (
    <>
      <Hero eyebrow={t("settings.privacy")} title={t("settings.privacy")} lede={t("settings.privacyLede")} />
      {lock ? (
        <Card
          title={t("settings.lockMyna")}
          desc={rich(t("settings.lockDesc"), {
            link: (s) => (
              <button type="button" className="link" onClick={() => go({ to: "settings", page: "recovery" })}>
                {s}
              </button>
            ),
          })}
        >
          <div className="rows">
            <Item icon="lock" title={t("settings.askBeforeOpen")} desc={lockLine(lock)}>
              <div className="seg" role="group" aria-label={t("settings.lock")}>
                {lockModes(lock).map((m: LockMode) => (
                  <button key={m} aria-pressed={lock.mode === m} onClick={() => lock.mode !== m && setGoal(m)}>
                    {t(modeNames[m])}
                  </button>
                ))}
              </div>
            </Item>
            {lock.mode !== "off" ? (
              <>
                <Item icon="key" title={t("settings.changePin")} desc={lock.mode === "touchid" ? t("settings.changePinTouchId") : t("settings.changePinDesc")}>
                  <Button onClick={() => setGoal("change")}>{t("settings.changePin")}</Button>
                </Item>
                <Item icon="shield" title={t("settings.lockNow")} desc={mac ? t("settings.lockNowMac") : t("settings.lockNowTray")}>
                  <Button icon="lock" onClick={() => PrivacyService.Lock().then(setLock, fail)}>
                    {t("settings.lockNow")}
                  </Button>
                </Item>
              </>
            ) : null}
          </div>
        </Card>
      ) : null}
      <Card title={t("settings.thisComputer")}>
        <div className="rows">
          <Item icon="key" title={t("settings.keysLogins")} desc={mac ? t("settings.keysLoginsMac") : win ? t("settings.keysLoginsWindows") : t("settings.keysLoginsLinux")} />
          <Item icon="eye" title={t("settings.hideWindow")} desc={t("settings.hideWindowDesc")}>
            <Pill tone="ok">{t("settings.alwaysOn")}</Pill>
          </Item>
        </div>
      </Card>
      <Card title={t("settings.privacyScreen")} desc={t("settings.privacyScreenDesc")}>
        <div className="rows">
          <Item icon="eye" title={t("settings.privacyScreen")} desc={mac ? t("settings.privacyScreenMac") : t("settings.privacyScreenOther")}>
            <Toggle on={privacy.screen} label={t("settings.privacyScreen")} onChange={(screen) => savePrivacy({ screen }).catch(fail)} />
          </Item>
          <Item icon="layers" title={t("settings.background")} desc={t("settings.backgroundDesc")}>
            <Toggle on={privacy.background} label={t("settings.background")} onChange={(background) => savePrivacy({ background }).catch(fail)} />
          </Item>
        </div>
        <Note>{t("settings.onlyWindow")}</Note>
      </Card>
      <Card title={t("settings.howPrivate")} desc={t("settings.howPrivateDesc")} accent>
        <div className="rows">
          <Item icon="lock" title={t("settings.factStays")} desc={t("settings.factStaysDesc")} />
          <Item icon="laptop" title={t("settings.factSyncs")} desc={t("settings.factSyncsDesc")} />
          <Item icon="globe" title={t("settings.factPlatforms")} desc={t("settings.factPlatformsDesc")} />
          <Item icon="spark" title={t("settings.factAgent")} desc={t("settings.factAgentDesc")} />
        </div>
      </Card>
      {goal && lock ? <LockDialog lock={lock} goal={goal} onClose={() => setGoal(null)} /> : null}
    </>
  );
}
