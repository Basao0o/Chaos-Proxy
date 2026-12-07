import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

const proxyTarget = 'http://localhost:8080';

export default defineConfig({
  plugins: [react()],
  base: '/__chaos/ui/',
  build: {
    outDir: '../internal/dashboard/dist',
    emptyOutDir: true,
  },
  server: {
    port: 5173,
    proxy: {
      '/__chaos/events': proxyTarget,
      '/__chaos/logs': proxyTarget,
      '/__chaos/stats': proxyTarget,
      '/__chaos/rules': proxyTarget,
      '/__chaos/yaml': proxyTarget,
      '/__chaos/control': proxyTarget,
      '/users': proxyTarget,
      '/posts': proxyTarget,
      '/todos': proxyTarget,
      '/albums': proxyTarget,
      '/photos': proxyTarget,
      '/comments': proxyTarget,
    },
  },
});
