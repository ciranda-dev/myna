// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from "react";
import * as AccountService from "@bindings/accountservice";

let known: Promise<boolean> | undefined;

export function useAsksSystem(): boolean {
  const [asks, setAsks] = useState(false);
  useEffect(() => {
    (known ??= AccountService.AsksSystem()).then(setAsks, () => (known = undefined));
  }, []);
  return asks;
}
