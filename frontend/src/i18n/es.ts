// SPDX-License-Identifier: AGPL-3.0-only

import common from "@/i18n/es/common";
import app from "@/i18n/es/app";
import format from "@/i18n/es/format";
import errors from "@/i18n/es/errors";
import appearance from "@/i18n/es/appearance";
import posts from "@/i18n/es/posts";
import shell from "@/i18n/es/shell";
import stats from "@/i18n/es/stats";
import compose from "@/i18n/es/compose";
import scenes from "@/i18n/es/scenes";
import settings from "@/i18n/es/settings";
import devices from "@/i18n/es/devices";
import welcome from "@/i18n/es/welcome";
import lock from "@/i18n/es/lock";
import update from "@/i18n/es/update";
import type { Key } from "@/i18n/en";
import type { Message } from "@/i18n/types";

export const es: Record<Key, Message> = { ...common, ...app, ...format, ...errors, ...appearance, ...posts, ...shell, ...stats, ...compose, ...scenes, ...settings, ...devices, ...welcome, ...lock, ...update };
