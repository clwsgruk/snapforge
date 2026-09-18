import { fileURLToPath } from "node:url";

import react from "@vitejs/plugin-react";
import { viteStaticCopy } from "vite-plugin-static-copy";
import { defineConfig } from "vite-plus";

export default defineConfig({
  plugins: [
    react(),
    viteStaticCopy({
      targets: [
        {
          src: "node_modules/@canonical/ds-assets/icons/*.svg",
          dest: "icons",
          rename: { stripBase: true },
        },
      ],
    }),
  ],
  resolve: {
    alias: {
      "@canonical/react-ds-app": fileURLToPath(
        new URL("./node_modules/@canonical/react-ds-app/dist/esm/index.js", import.meta.url),
      ),
      "@canonical/react-ds-global": fileURLToPath(
        new URL("./node_modules/@canonical/react-ds-global/dist/esm/index.js", import.meta.url),
      ),
    },
    tsconfigPaths: true,
  },
  build: {
    outDir: "../internal/httpserver/dist",
    emptyOutDir: true,
  },
  server: {
    proxy: {
      "/api": "http://127.0.0.1:8080",
    },
  },
  lint: {
    plugins: ["oxc", "typescript", "import", "unicorn", "react", "vitest"],
    jsPlugins: ["@stylistic/eslint-plugin"],
    categories: {
      correctness: "error",
      suspicious: "error",
    },
    rules: {
      "@stylistic/padding-line-between-statements": [
        "error",
        { blankLine: "always", prev: "*", next: ["const", "let", "var"] },
        { blankLine: "always", prev: ["const", "let", "var"], next: "*" },
        {
          blankLine: "any",
          prev: ["singleline-const", "singleline-let", "singleline-var"],
          next: ["singleline-const", "singleline-let", "singleline-var"],
        },
        { blankLine: "always", prev: "*", next: ["return", "throw"] },
        { blankLine: "always", prev: "*", next: ["block-like", "if"] },
        { blankLine: "always", prev: ["block-like", "if"], next: "*" },
      ],
      "import/no-cycle": "error",
      "import/extensions": ["error", { js: "never" }],
      "max-lines": ["error", { max: 1000, skipComments: true, skipBlankLines: true }],
      "max-lines-per-function": ["error", { max: 400, skipComments: true, skipBlankLines: true }],
      "no-nested-ternary": "error",
      "no-unneeded-ternary": "error",
      "no-underscore-dangle": "off",
      "react/no-unstable-nested-components": ["error", { allowAsProps: true }],
      "no-restricted-imports": [
        "error",
        {
          patterns: [
            {
              regex: "^\\.\\./",
              message: "Use absolute imports with @monitor/* alias instead of relative paths",
            },
          ],
        },
      ],
      "oxc/no-barrel-file": "error",
      "typescript/no-explicit-any": "error",
      "typescript/explicit-function-return-type": "error",
      "typescript/no-unsafe-type-assertion": "error",
      "typescript/no-base-to-string": "error",
      "typescript/restrict-template-expressions": "error",
      "typescript/no-unnecessary-template-expression": "error",
      "typescript/no-redundant-type-constituents": "error",
      "typescript/no-floating-promises": "off",
      "typescript/unbound-method": "off",
      "unicorn/prefer-node-protocol": "error",
      "import/no-unassigned-import": "off",
      "import/no-named-as-default": "off",
      "unicorn/consistent-function-scoping": "off",
      "unicorn/prefer-add-event-listener": "off",
      "react/react-in-jsx-scope": "off",
    },
    options: {
      typeAware: true,
      typeCheck: true,
    },
  },
  test: {
    environment: "happy-dom",
    server: {
      deps: {
        inline: [/@canonical\/react-ds-/],
      },
    },
    setupFiles: ["./src/test-setup.ts"],
  },
  fmt: {
    printWidth: 120,
    experimentalSortImports: {
      groups: ["builtin", "external", "internal", ["parent", "sibling", "index"]],
      internalPattern: ["@monitor/"],
      newlinesBetween: true,
    },
  },
});
