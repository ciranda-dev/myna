// SPDX-License-Identifier: AGPL-3.0-only

import common from "@/i18n/pt-BR/common";
import app from "@/i18n/pt-BR/app";
import format from "@/i18n/pt-BR/format";
import errors from "@/i18n/pt-BR/errors";
import appearance from "@/i18n/pt-BR/appearance";
import posts from "@/i18n/pt-BR/posts";
import shell from "@/i18n/pt-BR/shell";
import stats from "@/i18n/pt-BR/stats";
import compose from "@/i18n/pt-BR/compose";
import scenes from "@/i18n/pt-BR/scenes";
import settings from "@/i18n/pt-BR/settings";
import devices from "@/i18n/pt-BR/devices";
import welcome from "@/i18n/pt-BR/welcome";
import lock from "@/i18n/pt-BR/lock";
import update from "@/i18n/pt-BR/update";
import type { Key } from "@/i18n/en";
import type { Message } from "@/i18n/types";

export const ptBR: Record<Key, Message> = { ...common, ...app, ...format, ...errors, ...appearance, ...posts, ...shell, ...stats, ...compose, ...scenes, ...settings, ...devices, ...welcome, ...lock, ...update };
