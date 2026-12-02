import { create } from "zustand";

export type ThemeChoice = "system" | "light" | "dark";

const STORAGE_KEY = "anm.theme";

function readChoice(): ThemeChoice {
  try {
    const v = localStorage.getItem(STORAGE_KEY);
    if (v === "light" || v === "dark") return v;
  } catch {
    // Storage can be unavailable; the choice then lasts for the page only.
  }
  return "system";
}

/** Applies the choice to the document. "system" leaves it to the media query in the tokens. */
export function applyTheme(choice: ThemeChoice) {
  const root = document.documentElement;
  if (choice === "system") root.removeAttribute("data-theme");
  else root.setAttribute("data-theme", choice);
}

type ThemeState = {
  choice: ThemeChoice;
  setChoice: (choice: ThemeChoice) => void;
};

export const useThemeStore = create<ThemeState>((set) => ({
  choice: readChoice(),
  setChoice: (choice) => {
    try {
      if (choice === "system") localStorage.removeItem(STORAGE_KEY);
      else localStorage.setItem(STORAGE_KEY, choice);
    } catch {
      // See readChoice.
    }
    applyTheme(choice);
    set({ choice });
  },
}));
