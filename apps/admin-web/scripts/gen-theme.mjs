// Writes src/theme.generated.css: the Tailwind theme scales (font size,
// spacing, radius) taken from the shared design tokens. Run it with
// `npm run generate` after packages/design-tokens/tokens.json changes.
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const tokensPath = fileURLToPath(new URL("../../../packages/design-tokens/tokens.json", import.meta.url));
const outPath = fileURLToPath(new URL("../src/theme.generated.css", import.meta.url));

/** The stylesheet for a tokens object. Exported so a test can compare it with the file. */
export function render(tokens) {
  const base = tokens.space[0].value;
  for (const step of tokens.space) {
    if (step.value % base !== 0) throw new Error(`space ${step.name} is not a multiple of the base step ${base}`);
  }
  const lines = [
    "/* Generated from packages/design-tokens/tokens.json by scripts/gen-theme.mjs; DO NOT EDIT. */",
    "@theme {",
    "  /* Only the token scales exist: a size that is not a token has no utility. */",
    "  --text-*: initial;",
    "  --radius-*: initial;",
    ...tokens.fontSize.flatMap((s) => [`  --text-${s.name}: ${s.value}px;`, `  --text-${s.name}--line-height: 1.5;`]),
    `  --spacing: ${base}px;`,
    ...tokens.radius.map((s) => `  --radius-${s.name}: ${s.value}px;`),
    "}",
    "",
  ];
  return lines.join("\n");
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  writeFileSync(outPath, render(JSON.parse(readFileSync(tokensPath, "utf8"))));
}
