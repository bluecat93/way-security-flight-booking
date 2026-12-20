import react from '@vitejs/plugin-react'
// vitest/config's defineConfig is Vite's, plus the `test` section below.
import { defineConfig } from 'vitest/config'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    // Forward every /api request to the Go REST server. The browser only ever
    // talks to localhost:5173, so no CORS setup is needed during development.
    proxy: {
      '/api': 'http://localhost:8080',
    },
  },
  test: {
    environment: 'jsdom', // a fake browser, so components can render in tests
    setupFiles: ['./src/test/setup.ts'],
  },
})
