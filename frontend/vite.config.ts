import { defineConfig } from "vite";

// The built files are embedded in the Go program, so they must load under a
// strict content security policy: no inline script, no inline style.
export default defineConfig({
  base: "/",
  oxc: { jsx: { runtime: "automatic", importSource: "preact" } },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    target: "es2022",
    // light-dark() in styles/theme.css is left as written. WebView2 and Safari 17.5 know it.
    cssTarget: ["chrome123", "safari17.5"],
    modulePreload: { polyfill: false },
    assetsInlineLimit: 0,
    cssCodeSplit: false,
    sourcemap: false,
    rollupOptions: {
      output: {
        entryFileNames: "assets/app.js",
        chunkFileNames: "assets/[name].js",
        assetFileNames: "assets/[name][extname]",
      },
    },
  },
});
