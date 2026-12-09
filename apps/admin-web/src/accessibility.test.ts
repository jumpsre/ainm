// Two properties of the console that a browser scan checks from outside and
// that can be established here from the sources: text on tinted backgrounds
// is readable in both themes, and a button whose accessible name is set by
// hand still contains the text it shows.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import ts from "typescript";
import { describe, expect, it } from "vitest";
import { catalogs } from "./i18n";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");

type Rgb = [number, number, number];
const hex = (value: string): Rgb => [1, 3, 5].map((i) => parseInt(value.slice(i, i + 2), 16)) as Rgb;
const mix = (a: Rgb, share: number, b: Rgb): Rgb => a.map((channel, i) => channel * share + b[i]! * (1 - share)) as Rgb;
function luminance([r, g, b]: Rgb): number {
  const linear = (c: number) => (c / 255 <= 0.03928 ? c / 255 / 12.92 : ((c / 255 + 0.055) / 1.055) ** 2.4);
  return 0.2126 * linear(r) + 0.7152 * linear(g) + 0.0722 * linear(b);
}
/** The WCAG contrast ratio of two colors. */
export function contrast(a: Rgb, b: Rgb): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number];
  return (hi + 0.05) / (lo + 0.05);
}

/** The token colors of a theme, read from the generated token stylesheet. */
function tokens(theme: "light" | "dark"): Record<string, Rgb> {
  const css = readFileSync(resolve(root, "../../packages/design-tokens/css/tokens.css"), "utf8");
  const block = theme === "light" ? /^:root \{([^}]*)\}/m.exec(css) : /:root\[data-theme="dark"\] \{([^}]*)\}/.exec(css);
  const colors: Record<string, Rgb> = {};
  for (const m of block![1]!.matchAll(/--color-([\w-]+): (#[0-9A-Fa-f]{6});/g)) colors[m[1]!] = hex(m[2]!);
  return colors;
}

/** The colors the console derives from the tokens in its stylesheet, computed for a theme. */
function derived(theme: "light" | "dark"): Record<string, Rgb> {
  const colors = tokens(theme);
  const css = readFileSync(resolve(root, "src/styles.css"), "utf8");
  const out: Record<string, Rgb> = {};
  for (const m of css.matchAll(/--((?:on-)?tint-[\w-]+): color-mix\(in srgb, var\(--color-([\w-]+)\) (\d+)%, var\(--color-([\w-]+)\)\);/g)) {
    out[m[1]!] = mix(colors[m[2]!]!, Number(m[3]) / 100, colors[m[4]!]!);
  }
  return out;
}

describe("contrast", () => {
  it("measures as WCAG does", () => {
    expect(contrast(hex("#000000"), hex("#FFFFFF"))).toBeCloseTo(21, 5);
    expect(contrast(hex("#777777"), hex("#FFFFFF"))).toBeCloseTo(4.48, 2);
    // What the browser scan reported for the old badge colors.
    expect(contrast(hex("#2563EB"), mix(hex("#2563EB"), 0.12, hex("#FFFFFF")))).toBeCloseTo(4.36, 1);
  });

  for (const theme of ["light", "dark"] as const) {
    it(`text on every tint reads at 4.5:1 or better in the ${theme} theme`, () => {
      const colors = tokens(theme);
      const mixed = derived(theme);
      const tones = ["primary", "success", "warning", "danger"];
      expect(Object.keys(mixed).sort()).toEqual([...tones.map((t) => `on-tint-${t}`), ...tones.map((t) => `tint-${t}`)].sort());
      const low: string[] = [];
      const check = (what: string, text: Rgb, background: Rgb) => {
        const ratio = contrast(text, background);
        if (ratio < 4.5) low.push(`${what}: ${ratio.toFixed(2)}`);
      };
      // Badges and the current navigation item: the tone's text on the tone's tint.
      for (const tone of tones) check(`${tone} badge`, mixed[`on-tint-${tone}`]!, mixed[`tint-${tone}`]!);
      // Callouts: body text on the warning tint.
      check("callout", colors.fg!, mixed["tint-warning"]!);
      check("danger callout", colors.fg!, mixed["tint-danger"]!);
      // The neutral badge and table headers.
      check("neutral badge", colors.fg!, colors["surface-2"]!);
      check("table header", colors["fg-muted"]!, colors["surface-2"]!);
      // Muted text, links and error text on the page and on cards.
      for (const background of ["bg", "surface"]) {
        check(`muted on ${background}`, colors["fg-muted"]!, colors[background]!);
        check(`link on ${background}`, colors.primary!, colors[background]!);
        check(`error on ${background}`, colors.danger!, colors[background]!);
      }
      // A dangerous item of a menu, under the pointer or the focus (10-ui-ux 4.2.1).
      check("danger on surface-2", colors.danger!, colors["surface-2"]!);
      expect(low).toEqual([]);
    });
  }

  it("the tinted components use the text color made for tints", () => {
    const badge = readFileSync(resolve(root, "src/components/ui/Badge.tsx"), "utf8");
    for (const tone of ["primary", "success", "warning", "danger"]) expect(badge).toContain(`bg-(--tint-${tone}) text-(--on-tint-${tone})`);
    const offenders: string[] = [];
    const walk = (dir: string) => {
      for (const name of readdirSync(dir)) {
        const file = join(dir, name);
        if (statSync(file).isDirectory()) walk(file);
        else if (file.endsWith(".tsx") && !file.endsWith(".test.tsx")) {
          // A tint and a raw tone as text color on the same element is the combination that was too faint.
          for (const m of readFileSync(file, "utf8").matchAll(/"[^"\n]*bg-\(--tint-(\w+)\)[^"\n]*"/g)) if (new RegExp(`text-\\(--color-(primary|success|warning|danger)\\)`).test(m[0])) offenders.push(`${file}: ${m[0]}`);
        }
      }
    };
    walk(resolve(root, "src"));
    expect(offenders).toEqual([]);
  });
});

describe("accessible names", () => {
  /** The message keys used in t("…") calls anywhere inside a node. */
  function keysIn(node: ts.Node): string[] {
    const keys: string[] = [];
    const visit = (n: ts.Node) => {
      if (ts.isCallExpression(n) && n.expression.getText() === "t" && n.arguments[0] && ts.isStringLiteralLike(n.arguments[0])) keys.push(n.arguments[0].text);
      ts.forEachChild(n, visit);
    };
    visit(node);
    return keys;
  }

  it("a button named by aria-label is named with the text it shows, in every language", () => {
    const pairs: Array<{ file: string; shown: string[]; label: string[] }> = [];
    const walk = (dir: string) => {
      for (const name of readdirSync(dir)) {
        const file = join(dir, name);
        if (statSync(file).isDirectory()) walk(file);
        else if (file.endsWith(".tsx") && !file.endsWith(".test.tsx")) {
          const source = ts.createSourceFile(file, readFileSync(file, "utf8"), ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
          const visit = (node: ts.Node) => {
            if (ts.isJsxElement(node)) {
              const attribute = node.openingElement.attributes.properties.find((p) => ts.isJsxAttribute(p) && p.name.getText() === "aria-label");
              const shown = node.children.flatMap((child) => (ts.isJsxExpression(child) ? keysIn(child) : []));
              if (attribute && shown.length > 0) pairs.push({ file, shown, label: keysIn(attribute) });
            }
            // A row action given as data (components/app/RowActions.tsx): its label is shown, its name names it.
            if (ts.isObjectLiteralExpression(node)) {
              const property = (key: string) => node.properties.find((p): p is ts.PropertyAssignment => ts.isPropertyAssignment(p) && p.name.getText() === key);
              const shown = property("label");
              const named = property("name");
              if (shown && named && keysIn(shown.initializer).length > 0) pairs.push({ file, shown: keysIn(shown.initializer), label: keysIn(named.initializer) });
            }
            ts.forEachChild(node, visit);
          };
          visit(source);
        }
      }
    };
    walk(resolve(root, "src"));
    // The row actions of every list are found, written out or given as data.
    expect(pairs.length).toBeGreaterThanOrEqual(15);

    const offenders: string[] = [];
    for (const [lang, catalog] of Object.entries(catalogs)) {
      const text = (key: string) => (catalog as Record<string, string>)[key]!.toLowerCase();
      for (const pair of pairs) {
        expect(pair.label.length, `${pair.file}: the aria-label comes from the catalogs`).toBeGreaterThan(0);
        // With a choice of texts (Enable or Disable), each shown text has a name that contains it.
        for (const shown of pair.shown) {
          if (!pair.label.some((label) => text(label).includes(text(shown)))) offenders.push(`${lang}: "${text(shown)}" is shown, but named ${pair.label.map((l) => `"${text(l)}"`).join(" / ")}`);
        }
      }
    }
    expect(offenders).toEqual([]);
  });
});
