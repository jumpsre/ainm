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
