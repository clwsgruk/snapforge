import react from "@vitejs/plugin-react";
import deslop, { recommendedRules } from "ai-deslop";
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
    tsconfigPaths: true,
  },
  build: {
    outDir: "../internal/dashboard/dist",
    emptyOutDir: true,
  },
  server: {
    proxy: {
      "/api": "http://127.0.0.1:8080",
    },
  },
  lint: {
    plugins: ["oxc", "typescript", "import", "unicorn", "react", "vitest"],
    jsPlugins: ["@stylistic/eslint-plugin", "ai-deslop"],
    categories: {
      correctness: "error",
      suspicious: "error",
    },
    rules: {
      ...Object.fromEntries(Object.keys(deslop.rules).map((name) => [`deslop/${name}`, "error"] as const)),
      ...recommendedRules,
      "deslop/canonical-class-names": "off",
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
      "typescript/unbound-method": "off",
      "unicorn/prefer-node-protocol": "error",
      "import/no-unassigned-import": "off",
      "import/no-named-as-default": "off",
      "unicorn/consistent-function-scoping": "off",
      "unicorn/prefer-add-event-listener": "off",
      "react/react-in-jsx-scope": "off",
    },
    overrides: [
      {
        files: ["**/*.tailwind.{js,jsx,ts,tsx}"],
        rules: {
          "deslop/canonical-class-names": ["error", { cssPath: "./node_modules/tailwindcss/index.css" }],
        },
      },
      {
        files: ["src/lib/json.ts"],
        rules: { "deslop/no-runtime-typeof": ["error", { allowInTypeGuards: true }] },
      },
    ],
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
    // Canonical KB topics require two blank lines before top-level headings.
    ignorePatterns: ["**/.kb/*.md"],
    printWidth: 120,
    sortImports: {
      groups: ["builtin", "external", "internal", ["parent", "sibling", "index"]],
      internalPattern: ["@monitor/"],
      newlinesBetween: true,
    },
  },
});
