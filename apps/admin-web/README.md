# admin-web

The web admin console.

```sh
npm ci
npm run dev        # http://localhost:5173, API requests go to 127.0.0.1:8080
npm run typecheck
npm run lint
npm run test
npm run build
npm run generate   # after packages/contracts/openapi/admin-v1.yaml changes
```

- `src/api/schema.d.ts` is generated from the contract. A test fails when it is stale.
- `src/pages/registry.tsx` lists every page. The navigation and the router are built from it.
- Colors come from `packages/design-tokens/css/tokens.css`: components refer to the token variables, and the few colors without a token (tints, text on a filled button, the veil behind a dialog) are derived from tokens in `src/styles.css`. Font sizes and radii come from `src/theme.generated.css`, which `npm run generate` writes from `packages/design-tokens/tokens.json`; spacing uses that file's base step, and components use only the multiples the tokens list. Tests fail when the generated file is stale; when a component uses a font size, radius, padding, margin or gap that is not a token step; when a utility takes an arbitrary value; or when a color value or a shadow is written out. Widths and heights of controls (such as the 44px touch target) are not covered by the tokens or by these tests.
- Text comes from `src/i18n`. English defines the keys; a test checks every language has them all.
- There is no mock data in the application. Component tests stand in for the API with `src/test/server.ts`, which is not part of the build; a test checks that.
