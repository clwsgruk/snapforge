# Frontend structure rules

These instructions apply below `frontend/`.

- Follow [the architecture guide](../docs/architecture.md): page features belong in `src/views/<feature>/` with optional `components/`, `hooks/`, and `lib/` concerns.
- Use kebab-case filenames and colocate `*.test.ts` or `*.test.tsx`; do not add `__tests__/` directories.
- Start code inside its feature. Move it to `src/lib/`, `src/components/`, or `src/hooks/` only when a concrete second feature consumes it.
- Import across parent directories with the `@monitor/*` alias. Keep imports explicit and do not add barrel files solely to shorten paths.
- Keep source files near the 500-line structural target and below the configured oxlint limits.
- `vite.config.ts` carries the Prism-derived oxfmt and oxlint policy. `vp check` must pass without warnings.

## Pragma design system

- Use Pragma (`@canonical/react-ds-*` and `@canonical/styles`) for the application shell, design-system components, and tokens. Do not introduce Vanilla Framework or `@canonical/react-components` classes, Sass imports, or compatibility wrappers.
- Follow Pragma's structured composition APIs, such as `ApplicationLayout`, `SideNavigation`, and `Card.Header`/`Card.Content`; use semantic HTML for a surface that Pragma does not yet provide.
- Import the global `@canonical/styles` stylesheet once in `src/main.tsx`. Keep shell and cross-feature additions in `src/styles.css`, colocate feature-specific styles with their owning view or component, and prefer Pragma design tokens over literal colours and spacing.
- Pragma is pre-1.0 and its APIs can change. Before adding or upgrading a component, inspect the current official `canonical/pragma` documentation and component types, using the configured MCP tooling when available.
- Pragma `Icon` and icon-bearing component props load SVGs from `/icons` at runtime. Do not use them unless the build also serves the required `@canonical/ds-assets` files and production verification covers those requests.

## CSS ownership and reuse

- Keep styles with the component or view that owns their markup. Reserve
  `src/styles.css` for document/application layout and intentionally shared
  additions; do not reference feature-internal classes from shell styles.
- Before adding a custom rule, check existing presentation patterns and Pragma
  props, variants, composition APIs, and tokens. Share a coherent UI component
  when two concrete consumers need it; keep feature-specific layouts local.
- Scope custom presentation under application-owned classes. Do not globally
  repaint Pragma components through selectors such as `.ds.chip` or `.ds.button`.
- Avoid selectors that depend on Pragma's internal markup and avoid `!important`.
  Where an upstream limitation makes either necessary, colocate and narrowly
  scope the override, and comment its reason and removal condition. Resolve
  application-owned cascade conflicts through ownership and composition.
- Render repository patches and logs as text in a bounded scroll area. Keep the
  fetch on demand and use the digest from the verified snapshot's reference.
- For CSS refactors, compare deterministic visual fixtures at the affected
  desktop and mobile widths and check keyboard focus and overflow. Use the
  existing `frontend/visual/` suite; screenshot capture alone does not establish
  visual equivalence. Keep review captures and reports out of git.

## Testing

- Name the Snapforge behavior a check protects and exercise it at the lowest layer where it can fail. Keep a browser case for keyboard focus, responsive overflow and representative operator submissions. Use component tests for view state and the Go handler for trust decisions.
- Use a small current HTTP fixture for client tests. Add only the fields each scenario reads. Retire exclusive fixtures and mocks when their routes go away.
- Use Hegel for parsing, validation and link handling. Generate valid inputs and realistic boundary mutations with independent expected results. Keep named examples for known regressions and behaviors the property misses. Use the upstream Hegel authoring and review guidance when changing properties.
- Run `bun run test:visual` for the default browser journeys, `bun run test:design` for the desktop, tablet and mobile captures, and `bun run test:production` after a build to verify shipped assets. Inspect captures when changing layout.
