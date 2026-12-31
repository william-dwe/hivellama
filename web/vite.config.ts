import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// Built into the Go program. File names are fixed and flat, to match the hub's route.
export default defineConfig({
  base: '/dashboard/',
  plugins: [react()],
  build: {
    outDir: '../internal/handler/dashboard/dist',
    emptyOutDir: true,
    assetsDir: '',
    modulePreload: false,
    rollupOptions: { output: { entryFileNames: 'app.js', assetFileNames: '[name][extname]' } },
    cssCodeSplit: false,
  },
  // `npm run dev` against a running hub: HIVE_HUB=http://<hub>:11600
  server: { proxy: { '/hive': process.env.HIVE_HUB ?? 'http://127.0.0.1:11600' } },
})
