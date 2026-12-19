// SPDX-License-Identifier: AGPL-3.0-only

import { t, type Key } from "@/i18n/index";

export const mod = typeof navigator !== "undefined" && navigator.platform.toLowerCase().includes("mac") ? "⌘" : "Ctrl";

const rows: [title: Key, desc: Key, keys: string[]][] = [
  ["shell.shortcutSearchJump", "shell.shortcutSearchJumpDesc", [mod, "K"]],
  ["shell.shortcutSearchPosts", "shell.shortcutSearchPostsDesc", ["/"]],
  ["shell.shortcutNewPost", "shell.shortcutNewPostDesc", [mod, "N"]],
  ["shell.shortcutSettings", "shell.shortcutSettingsDesc", [mod, ","]],
  ["shell.shortcutApprove", "shell.shortcutApproveDesc", [mod, "Enter"]],
  ["shell.shortcutSendNow", "shell.shortcutSendNowDesc", [mod, "Shift", "Enter"]],
  ["shell.shortcutRange", "shell.shortcutRangeDesc", ["Shift", "Click"]],
  ["shell.shortcutCompact", "shell.shortcutCompactDesc", [mod, "Shift", "D"]],
  ["shell.shortcutBack", "shell.shortcutBackDesc", ["Esc"]],
];

export const shortcuts = (): [title: string, desc: string, keys: string[]][] =>
  rows.map(([title, desc, keys]) => [t(title), t(desc, { mod }), keys.map((k) => (k === "Click" ? t("shell.keyClick") : k))]);
