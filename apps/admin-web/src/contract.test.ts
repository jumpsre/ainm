// @vitest-environment node
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, readdirSync, rmSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import ts from "typescript";
import { build } from "vite";
import { describe, expect, it } from "vitest";
import { parse } from "yaml";
import { catalogs } from "./i18n";
import { en } from "./i18n/en";

const root = resolve(__dirname, "..");
const contractPath = resolve(root, "../../packages/contracts/openapi/admin-v1.yaml");
const contract = parse(readFileSync(contractPath, "utf8")) as {
  info: { version: string };
  components: { schemas: { ErrorCode: { enum: string[] }; RoleName: { enum: string[] }; SkippedInbound: { properties: { reason: { enum: string[] } } } } };
};

function sourceFiles(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    return statSync(path).isDirectory() ? sourceFiles(path) : [path];
  });
}

describe("the contract", () => {
  it("generated types are what the contract generates now", () => {
    const out = mkdtempSync(join(tmpdir(), "anm-schema-"));
    try {
      const target = join(out, "schema.d.ts");
      execFileSync(process.execPath, [resolve(root, "node_modules/openapi-typescript/bin/cli.js"), contractPath, "-o", target], { stdio: "pipe" });
      expect(readFileSync(target, "utf8")).toBe(readFileSync(resolve(root, "src/api/schema.d.ts"), "utf8"));
    } finally {
      rmSync(out, { recursive: true, force: true });
    }
  });

  it("every error code has a message in every language", () => {
    const codes = [...contract.components.schemas.ErrorCode.enum, "NETWORK"];
    expect(codes.length).toBeGreaterThan(10);
    for (const [lang, catalog] of Object.entries(catalogs)) {
      for (const code of codes) {
        const text = (catalog as Record<string, string>)[`error.${code}`];
        expect(text, `${lang}: error.${code}`).toBeTruthy();
      }
    }
    // And no message for a code the contract does not have.
    const known = new Set(codes.map((c) => `error.${c}`));
    for (const key of Object.keys(en)) {
      if (key.startsWith("error.")) expect(known.has(key), key).toBe(true);
    }
  });

  it("is the revision these pages are written for", () => {
    expect(contract.info.version).toBe("1.3.0-m2c");
  });

  it("every reason an inbound is skipped has a message in every language", () => {
    const reasons = contract.components.schemas.SkippedInbound.properties.reason.enum;
    expect(reasons.length).toBeGreaterThan(0);
    for (const [lang, catalog] of Object.entries(catalogs)) {
      for (const reason of reasons) expect((catalog as Record<string, string>)[`panels.skipped.reason.${reason}`], `${lang}: ${reason}`).toBeTruthy();
    }
  });

  it("every role has a name in every language", () => {
    for (const [lang, catalog] of Object.entries(catalogs)) {
      for (const role of contract.components.schemas.RoleName.enum) {
        expect((catalog as Record<string, string>)[`role.${role}`], `${lang}: role.${role}`).toBeTruthy();
      }
    }
  });
});

describe("the catalogs", () => {
  it("say a number in English without a plural that is wrong for one (M3g)", () => {
    // "1 rows read" is wrong; "Rows read: 1" is right for any number (docs/plan/M3g-plan.md 2.5, 4.4).
    // The pattern of the plan: a placeholder followed by a word ending in s. A name followed by a verb
    // ("{address} is") matches it too, without being a number before a noun.
    const verbs = new Set(["is", "stays", "becomes", "as"]);
    const wrong = Object.entries(en).flatMap(([key, text]) => [...text.matchAll(/\{[a-z]+\} ([A-Za-z]+s)\b/g)].filter((m) => !verbs.has(m[1]!)).map((m) => `${key}: ${m[0]}`));
    expect(wrong).toEqual([]);
  });

  it("say “停用” for what an admin switched off here, and keep “禁用” for the upstream side (M3h)", () => {
    // docs/design/10-ui-ux.md 2.5: a state an admin set in this console is never called “禁用”.
    // The one state label about the upstream is the allocation that waits for it.
    const upstream = new Set(["allocations.status.revoking"]);
    const wrong = Object.entries(catalogs.zh as Record<string, string>).filter(([key, text]) => /\.status\./.test(key) && text.includes("禁用") && !upstream.has(key));
    expect(wrong).toEqual([]);
  });

  it("have no message that nothing shows", () => {
    // The application's own code, where messages are asked for by key.
    const code = sourceFiles(resolve(root, "src"))
      .filter((f) => /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) && !f.includes(join("src", "test")) && !f.includes(join("src", "i18n")))
      .map((f) => readFileSync(f, "utf8"))
      .join("\n");
    // A key built at run time, such as `role.${name}`, stands for every key it can make.
    const built = [...code.matchAll(/`([\w.-]*\$\{[^`]*)`/g)].map(
      (m) => new RegExp(`^${m[1]!.split(/\$\{[^}]*\}/).map((part) => part.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("[\\w-]+")}$`),
    );
    const unused = Object.keys(en).filter((key) => !code.includes(`"${key}"`) && !built.some((re) => re.test(key)));
    expect(unused).toEqual([]);
  });
});

describe("the design tokens", () => {
  // The application's own components: not the tests, nor the helpers only tests use.
  const tsx = () => sourceFiles(resolve(root, "src")).filter((f) => f.endsWith(".tsx") && !/\.test\.tsx$/.test(f) && !f.includes(join("src", "test")));

  it("Tailwind's size scales are what the tokens generate now", async () => {
    const { render } = (await import(resolve(root, "scripts/gen-theme.mjs"))) as { render: (tokens: unknown) => string };
    const tokens = JSON.parse(readFileSync(resolve(root, "../../packages/design-tokens/tokens.json"), "utf8"));
    expect(readFileSync(resolve(root, "src/theme.generated.css"), "utf8")).toBe(render(tokens));
  });

  it("components use only font sizes and radii that are tokens", () => {
    const tokens = JSON.parse(readFileSync(resolve(root, "../../packages/design-tokens/tokens.json"), "utf8")) as {
      fontSize: Array<{ name: string }>;
      radius: Array<{ name: string }>;
    };
    const sizes = new Set(tokens.fontSize.map((s) => s.name));
    const radii = new Set(tokens.radius.map((s) => s.name));
    const offenders: string[] = [];
    for (const file of tsx()) {
      const text = readFileSync(file, "utf8");
      for (const m of text.matchAll(/(?<![\w-])text-(xs|sm|base|md|lg|xl|[2-9]xl)(?![\w-])/g)) {
        if (!sizes.has(m[1]!)) offenders.push(`${file}: ${m[0]}`);
      }
      for (const m of text.matchAll(/(?<![\w-])rounded(?:-(\w+))?(?![\w-])/g)) {
        if (!m[1] || !radii.has(m[1])) offenders.push(`${file}: ${m[0]}`);
      }
    }
    expect(offenders).toEqual([]);
  });

  it("padding, margin and gap use only the steps of the spacing scale", () => {
    const tokens = JSON.parse(readFileSync(resolve(root, "../../packages/design-tokens/tokens.json"), "utf8")) as { space: Array<{ value: number }> };
    const base = tokens.space[0]!.value;
    // Tailwind multiplies the base step: p-4 is 4 x base. Zero is always allowed.
    const steps = new Set(["0", ...tokens.space.map((s) => String(s.value / base))]);
    const offenders: string[] = [];
    for (const file of tsx()) {
      for (const m of readFileSync(file, "utf8").matchAll(/(?<![\w-])-?(?:p[xytblr]?|m[xytblr]?|gap(?:-[xy])?|space-[xy])-([\w.]+)(?![\w-])/g)) {
        if (m[1] !== "auto" && !steps.has(m[1]!)) offenders.push(`${file}: ${m[0]}`);
      }
    }
    expect(offenders).toEqual([]);
  });

  it("no utility takes an arbitrary value: sizes outside the scales cannot be written inline", () => {
    const offenders = tsx().flatMap((file) => [...readFileSync(file, "utf8").matchAll(/[\w-]+-\[[^\]]+\]/g)].map((m) => `${file}: ${m[0]}`));
    expect(offenders).toEqual([]);
  });

  it("no color is written out in a component or in the app's stylesheet", () => {
    const names = "black|white|gray|slate|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose";
    const color = new RegExp(`#[0-9a-fA-F]{3,8}\\b|\\brgba?\\(|\\bhsla?\\(|\\b(?:bg|text|border|ring|outline|fill|stroke|shadow|accent|divide|from|to|via)-(?:${names})\\b|\\bshadow(?:-(?:sm|md|lg|xl|2xl))?\\b`);
    const files = [...tsx(), resolve(root, "src/styles.css")];
    expect(files.filter((f) => color.test(readFileSync(f, "utf8")))).toEqual([]);
  });

  it("no text is written into the markup: it all comes from the catalogs", () => {
    // Language names are shown in their own language by design.
    const allowed = new Set(["English", "简体中文", "••••••••"]);
    const textAttributes = new Set(["aria-label", "aria-description", "title", "placeholder", "alt", "label", "hint", "error", "caption", "body", "confirmLabel", "typeLabel"]);
    const offenders: string[] = [];
    for (const file of tsx()) {
      const source = ts.createSourceFile(file, readFileSync(file, "utf8"), ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
      const visit = (node: ts.Node) => {
        if (ts.isJsxText(node)) {
          const text = node.text.trim();
          if (/\p{L}/u.test(text) && !allowed.has(text)) offenders.push(`${file}: ${text}`);
        }
        if (ts.isJsxAttribute(node) && node.initializer && ts.isStringLiteral(node.initializer) && textAttributes.has(node.name.getText())) {
          const text = node.initializer.text.trim();
          if (/\p{L}/u.test(text) && !allowed.has(text)) offenders.push(`${file}: ${node.name.getText()}="${text}"`);
        }
        ts.forEachChild(node, visit);
      };
      visit(source);
    }
    expect(offenders).toEqual([]);
  });
});

describe("languages", () => {
  it("have the same keys, none empty, with the same placeholders", () => {
    const keys = Object.keys(en).sort();
    for (const [lang, catalog] of Object.entries(catalogs)) {
      expect(Object.keys(catalog).sort(), lang).toEqual(keys);
      for (const key of keys) {
        const text = (catalog as Record<string, string>)[key]!;
        expect(text.trim(), `${lang}: ${key}`).not.toBe("");
        const placeholders = (s: string) => (s.match(/\{[a-z]+\}/g) ?? []).sort();
        expect(placeholders(text), `${lang}: ${key}`).toEqual(placeholders((en as Record<string, string>)[key]!));
      }
    }
  });
});

describe("no mock data in the product", () => {
  const marker = /\bmock\b|MOCK|msw/i;

  it("the application's source has none: test doubles live in test files only", () => {
    const offenders = sourceFiles(resolve(root, "src"))
      .filter((f) => /\.(ts|tsx)$/.test(f))
      .filter((f) => !/\.test\.tsx?$/.test(f) && !f.includes(`${join("src", "test")}`) && !f.endsWith("schema.d.ts"))
      .filter((f) => marker.test(readFileSync(f, "utf8")));
    expect(offenders).toEqual([]);
  });

  it("the production build has none", async () => {
    const outDir = mkdtempSync(join(tmpdir(), "anm-build-"));
    try {
      await build({ root, logLevel: "silent", build: { outDir, emptyOutDir: true } });
      const files = sourceFiles(outDir);
      expect(files.some((f) => f.endsWith(".js"))).toBe(true);
      // The application has no mock module at all (the test above). Should a
      // development-only one ever be added, it must carry the on-screen
      // marker "MOCK", a string a minifier cannot rename.
      const offenders = files.filter((f) => /\.(js|css|html)$/.test(f)).filter((f) => /MOCK|mock-data/.test(readFileSync(f, "utf8")));
      expect(offenders).toEqual([]);
    } finally {
      rmSync(outDir, { recursive: true, force: true });
    }
  }, 120_000);
});
