// SPDX-License-Identifier: AGPL-3.0-only

import { Component, type ReactNode } from "react";
import { useT } from "@/i18n/index";
import { Button } from "@/ui/Button";
import { EmptyState } from "@/ui/Bits";

interface State {
  failed: boolean;
}

export class Boundary extends Component<{ children: ReactNode; onReset?: () => void; resetKey?: string }, State> {
  state: State = { failed: false };

  static getDerivedStateFromError(): State {
    return { failed: true };
  }

  componentDidUpdate(prev: { resetKey?: string }) {
    if (this.state.failed && prev.resetKey !== this.props.resetKey) this.setState({ failed: false });
  }

  render() {
    if (!this.state.failed) return this.props.children;
    return (
      <Failed
        onRetry={() => {
          this.setState({ failed: false });
          this.props.onReset?.();
        }}
      />
    );
  }
}

function Failed({ onRetry }: { onRetry: () => void }) {
  const t = useT();
  return (
    <div className="boundary">
      <EmptyState
        icon="warn"
        title={t("common.screenFailed")}
        action={
          <Button icon="retry" onClick={onRetry}>
            {t("common.tryAgain")}
          </Button>
        }
      >
        <p>{t("common.screenFailedBody")}</p>
      </EmptyState>
    </div>
  );
}
