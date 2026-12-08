import { useEffect } from "react";
import { useLocation } from "react-router-dom";
import { create } from "zustand";

type CrumbState = {
  /** The page the name belongs to: a name never shows on another page. */
  path: string | null;
  name: string | null;
  set: (path: string | null, name: string | null) => void;
};

export const useCrumbStore = create<CrumbState>((set) => ({
  path: null,
  name: null,
  set: (path, name) => set({ path, name }),
}));

/**
 * Names what a detail page shows, for the last step of the breadcrumb
 * (docs/design/10-ui-ux.md 4.1.1). Undefined while it is not known yet:
 * the breadcrumb then ends at the list.
 */
export function useCrumb(name: string | undefined) {
  const { pathname } = useLocation();
  const set = useCrumbStore((s) => s.set);
  useEffect(() => {
    set(pathname, name ?? null);
    return () => set(null, null);
  }, [pathname, name, set]);
}
