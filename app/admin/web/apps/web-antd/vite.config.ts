import process from 'node:process';

import { defineConfig } from '@vben/vite-config';

const backendOrigin =
  process.env.VITE_ADMIN_BACKEND_ORIGIN || 'http://127.0.0.1:20020';

export default defineConfig(async () => {
  return {
    application: {},
    vite: {
      preview: {
        port: 20_022,
        strictPort: true,
        proxy: {
          '/v1': {
            changeOrigin: true,
            target: backendOrigin,
          },
        },
      },
      resolve: {
        dedupe: ['@horonlee/plateau-utils', '@servora/proto-utils'],
      },
      server: {
        allowedHosts: ['admin.framework.localhost'],
        ws: { clientPort: 443, protocol: 'wss' },
        port: 20_022,
        strictPort: true,
        proxy: {
          '/v1': {
            changeOrigin: true,
            target: backendOrigin,
          },
        },
      },
    },
  };
});
