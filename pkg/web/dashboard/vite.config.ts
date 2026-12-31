import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'

// Assets рядом с исходниками для pkg/web/embed.go; emptyOutDir:false, чтобы Vite их не стёр.
export default defineConfig({
  plugins: [react()],
  // Бандл может отдаваться с любого префикса.
  base: './',
  build: {
    outDir: '.',
    emptyOutDir: false,
    assetsDir: 'assets',
  },
  server: {
    proxy: {
      '/api': 'http://localhost:8080',
      '/ws': { target: 'ws://localhost:8080', ws: true },
    },
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    // Raw CSS imports for skin contract tests; Vitest otherwise yields empty strings.
    css: true,
  },
})
