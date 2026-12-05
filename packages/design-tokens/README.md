# design-tokens

`tokens.json` is the single source of the design tokens. Do not edit the
generated files; edit `tokens.json` and run:

```sh
go run ./cmd/gen
```

| Output | For |
|---|---|
| `tokens/tokens_gen.go` | the desktop client (`import ".../packages/design-tokens/tokens"`) |
| `css/tokens.css` | the admin web (CSS custom properties, light and dark) |

`go test ./...` fails when a generated file is stale, when a token the
design specification requires is missing, or when a color pair falls below
the WCAG contrast the specification sets (4.5:1 for text, 3:1 for status
colors).

## The client group

`tokens.json` also has a `client` group: the desktop client's own colors and
scales from `docs/design/10-ui-ux.md` section 2.2.1 (the v3 client design).
The shared tokens above, their scales and what the admin web generates from
them do not depend on it.

- Colors may be translucent, written `rgba(r,g,b,a)`; in Go they are
  `tokens.ClientLight` / `tokens.ClientDark` (`ClientColor` with an alpha),
  in CSS `--client-<name>` in both themes.
- Scales are `ClientFontSize*`, `ClientSpace*` and `ClientRadius*` in Go,
  `--client-font-size-*`, `--client-space-*` and `--client-radius-*` in CSS.

`go test ./...` also fails when the client group differs from the table in
section 2.2.1 (token by token, both themes, and the three scales), or when a
pair that section lists falls below its contrast (4.5:1 for text, 3:1 for
status graphics, with translucent colors composited over `bg` first).
