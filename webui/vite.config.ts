import { defineConfig } from 'vite';
import { resolve } from 'node:path';

export default defineConfig({
  esbuild: {
    jsx: 'automatic',
    jsxImportSource: 'preact',
  },
  build: {
    outDir: resolve(__dirname, '../daemon/webui/dist'),
    emptyOutDir: true,
    sourcemap: false,
    minify: 'esbuild',
    rollupOptions: {
      input: {
        admin: resolve(__dirname, 'index.html'),
        companion: resolve(__dirname, 'companion.html'),
      },
    },
  },
});
