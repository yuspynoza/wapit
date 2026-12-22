import ui from '@nuxt/ui/vite';
import vue from '@vitejs/plugin-vue';
import { defineConfig } from 'vite';

// "make dev" runs the Go server that these requests go to.
const server = 'http://127.0.0.1:3030';

export default defineConfig({
  plugins: [
    vue(),
    ui({
      router: false,
      autoImport: { imports: ['vue', '@vueuse/core'] },
      ui: { colors: { primary: 'emerald', neutral: 'stone' } },
      // The binary must work offline, so no icon may come from the Iconify API.
      icon: { clientBundle: { scan: { globInclude: ['src/**/*.{vue,ts}'] } } },
      experimental: { componentDetection: true },
    }),
  ],
  build: { chunkSizeWarningLimit: 1000 },
  server: { proxy: { '/wapit': server, '/statics': server } },
});
