// SPDX-License-Identifier: AGPL-3.0-only

import common from "@/i18n/en/common";
import app from "@/i18n/en/app";
import format from "@/i18n/en/format";
import errors from "@/i18n/en/errors";
import appearance from "@/i18n/en/appearance";
import posts from "@/i18n/en/posts";
import shell from "@/i18n/en/shell";
import stats from "@/i18n/en/stats";
import compose from "@/i18n/en/compose";
import scenes from "@/i18n/en/scenes";
import settings from "@/i18n/en/settings";
import devices from "@/i18n/en/devices";
import welcome from "@/i18n/en/welcome";
import lock from "@/i18n/en/lock";
import update from "@/i18n/en/update";

export const en = { ...common, ...app, ...format, ...errors, ...appearance, ...posts, ...shell, ...stats, ...compose, ...scenes, ...settings, ...devices, ...welcome, ...lock, ...update };
export type Key = keyof typeof en;
