import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../api/errors";
import { useToastStore } from "../components/ui";
import { useT } from "../i18n";

/**
 * Runs something that changes data: refreshes what is on screen afterwards
 * and says so when it failed. Returns whether it succeeded.
 */
export function useAction() {
  const t = useT();
  const queryClient = useQueryClient();
  const showToast = useToastStore((s) => s.show);
  const [busy, setBusy] = useState(false);

  const run = async (action: () => Promise<unknown>, done?: string): Promise<boolean> => {
    setBusy(true);
    try {
      await action();
      await queryClient.invalidateQueries();
      if (done) showToast(done);
      return true;
    } catch (e) {
      showToast(errorMessage(t, e), "error");
      // A conflict means the screen is out of date: show what is there now.
      await queryClient.invalidateQueries();
      return false;
    } finally {
      setBusy(false);
    }
  };
  return { run, busy };
}

/** Why a button that changes data is disabled for an admin without the permission. */
export function useWriteGuard(allowed: boolean): string | undefined {
  const t = useT();
  return allowed ? undefined : t("perm.readOnly");
}
