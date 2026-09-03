# Frontend structure rules

These instructions apply below `frontend/`.

- Follow [CODE-STRUCTURE.md](../CODE-STRUCTURE.md): page features belong in `src/views/<feature>/` with optional `components/`, `hooks/`, and `lib/` concerns.
- Use kebab-case filenames and colocate `*.test.ts` or `*.test.tsx`; do not add `__tests__/` directories.
- Start code inside its feature. Move it to `src/lib/`, `src/components/`, or `src/hooks/` only when a concrete second feature consumes it.
- Import across parent directories with the `@monitor/*` alias. Keep imports explicit and do not add barrel files solely to shorten paths.
- Keep source files near the 500-line structural target and below the configured oxlint limits.
- `vite.config.ts` carries the Prism-derived oxfmt and oxlint policy. `vp check` must pass without warnings.
