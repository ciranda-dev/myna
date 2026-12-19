// SPDX-License-Identifier: AGPL-3.0-only

import { usePref, usePrefValue } from "@/lib/prefs";
import { themeOf, type Theme } from "@/lib/theme";
import { LANGUAGES, computerLanguage, isAuto, pickLanguage, useLang, useT, type Key } from "@/i18n/index";
import { Card, Item, Pill } from "@/ui/Bits";
import { Toggle } from "@/ui/Field";
import { Flag } from "@/ui/Flag";
import { Hero } from "@/screens/settings/Settings";

const choices: { id: Theme; name: Key; note: Key; art: string }[] = [
  { id: "dark", name: "appearance.dark", note: "appearance.darkNote", art: "tp" },
  { id: "light", name: "appearance.light", note: "appearance.lightNote", art: "tp light" },
  { id: "system", name: "appearance.system", note: "appearance.systemNote", art: "tp sys" },
];

export function Appearance() {
  const t = useT();
  const [dense, setDense] = usePref("dense");
  const [stored, setTheme] = usePrefValue("theme", "dark");
  const theme = themeOf(stored);
  return (
    <>
      <Hero eyebrow={t("appearance.title")} title={t("appearance.title")} lede={t("appearance.lede")} />
      <Card title={t("appearance.theme")}>
        <div className="themes" role="group" aria-label={t("appearance.theme")}>
          {choices.map((c) => (
            <button key={c.id} className="theme" aria-pressed={theme === c.id} onClick={() => setTheme(c.id)}>
              <span className={c.art}>
                <b />
                <i />
              </span>
              <span className="row tight">
                <b>{t(c.name)}</b>
                {theme === c.id ? <Pill tone="ok">{t("common.inUse")}</Pill> : null}
              </span>
              <small>{t(c.note)}</small>
            </button>
          ))}
        </div>
      </Card>
      <Language />
      <Card title={t("appearance.density")} desc={t("appearance.densityDesc")}>
        <div className="seg start" role="group" aria-label={t("appearance.density")}>
          <button aria-pressed={!dense} onClick={() => setDense(false)}>
            {t("appearance.comfortable")}
          </button>
          <button aria-pressed={dense} onClick={() => setDense(true)}>
            {t("appearance.compact")}
          </button>
        </div>
      </Card>
    </>
  );
}

function Language() {
  const t = useT();
  const lang = useLang();
  usePrefValue("languageAuto", "1");
  const auto = isAuto();
  return (
    <Card title={t("appearance.language")} desc={t("appearance.languageDesc")}>
      <div className="langs" role="group" aria-label={t("appearance.language")}>
        {LANGUAGES.map((l) => (
          <button key={l.code} className="lang" aria-pressed={lang === l.code} onClick={() => pickLanguage(l.code)}>
            <Flag lang={l.code} size={28} />
            <span className="t">
              <span className="row tight">
                <b lang={l.code}>{l.name}</b>
                {lang === l.code ? <Pill tone="ok">{t("common.inUse")}</Pill> : null}
              </span>
              {l.english !== l.name ? <small>{l.english}</small> : null}
            </span>
          </button>
        ))}
      </div>
      <div className="rows">
        <Item icon="laptop" title={t("appearance.matchComputer")} desc={auto ? t("appearance.matchComputerOn", { name: LANGUAGES.find((l) => l.code === computerLanguage())?.name ?? "English" }) : t("appearance.matchComputerOff")}>
          <Toggle on={auto} label={t("appearance.matchComputer")} onChange={(on) => pickLanguage(on ? "auto" : lang)} />
        </Item>
      </div>
    </Card>
  );
}
