import { create } from "zustand";
import { en, type MessageKey } from "./en";
import { zh } from "./zh";

export type { MessageKey };
export type Lang = "en" | "zh";
export type LangChoice = "auto" | Lang;

export const catalogs: Record<Lang, Record<MessageKey, string>> = { en, zh };

const STORAGE_KEY = "anm.lang";

/** Maps a browser locale tag to a language the console is written in. */
export function resolveLang(locale: string): Lang {
  return locale.toLowerCase().startsWith("zh") ? "zh" : "en";
}

function readChoice(): LangChoice {
  try {
    const v = localStorage.getItem(STORAGE_KEY);
    if (v === "en" || v === "zh") return v;
  } catch {
    // Storage can be unavailable; the choice then lasts for the page only.
  }
  return "auto";
}

type LangState = {
  choice: LangChoice;
  setChoice: (choice: LangChoice) => void;
};

export const useLangStore = create<LangState>((set) => ({
  choice: readChoice(),
  setChoice: (choice) => {
    try {
      if (choice === "auto") localStorage.removeItem(STORAGE_KEY);
      else localStorage.setItem(STORAGE_KEY, choice);
    } catch {
      // See readChoice.
    }
    set({ choice });
  },
}));

export function effectiveLang(choice: LangChoice): Lang {
  return choice === "auto" ? resolveLang(globalThis.navigator?.language ?? "en") : choice;
}

/** Formats a message, replacing {name} placeholders. A missing key shows as the key. */
export function translate(lang: Lang, key: MessageKey, params?: Record<string, string | number>): string {
  let text: string = catalogs[lang][key] ?? en[key] ?? key;
  if (params) {
    for (const [name, value] of Object.entries(params)) {
      text = text.replaceAll(`{${name}}`, String(value));
    }
  }
  return text;
}

export type Translate = (key: MessageKey, params?: Record<string, string | number>) => string;

export function useT(): Translate {
  const lang = effectiveLang(useLangStore((s) => s.choice));
  return (key, params) => translate(lang, key, params);
}

export function useLang(): Lang {
  return effectiveLang(useLangStore((s) => s.choice));
}
