import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// ChronoDAG Studio 构建配置
// 强制设置 base: './' 确保部署至 GitHub Pages 子路径或任意静态目录时零 404
export default defineConfig({
  base: './',
  plugins: [react()],
  build: {
    target: 'es2022',
    outDir: 'dist',
    assetsDir: 'assets',
    sourcemap: false,
  },
  server: {
    port: 5173,
    strictPort: false,
  },
});
