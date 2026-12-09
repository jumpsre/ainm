import { useSyncExternalStore } from "react";

/**
 * Whether a CSS media query matches, kept up to date as the window changes.
 * Where the browser has no matchMedia (the test environment), it is
 * `fallback`.
 */
export function useMediaQuery(query: string, fallback = true): boolean {
  return useSyncExternalStore(
    (onChange) => {
      if (typeof window.matchMedia !== "function") return () => undefined;
      const list = window.matchMedia(query);
      list.addEventListener("change", onChange);
      return () => list.removeEventListener("change", onChange);
    },
    () => (typeof window.matchMedia === "function" ? window.matchMedia(query).matches : fallback),
    () => fallback,
  );
}

/** Wide enough for tables (docs/design/10-ui-ux.md 4.5): below it, lists are cards. */
export function useWide(): boolean {
  return useMediaQuery("(min-width: 768px)");
}
