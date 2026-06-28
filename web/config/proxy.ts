/**
 * 开发代理：前端 dev server 代理后端到 admin(:8080)。
 *
 * 注意（见 openspec/ARCHITECTURE.md 路由归属表）：
 * - /api/* → admin:8080（B 端 JWT 域，前端调它）
 * - /share/* → admin:8080（评估报告分享，公开 + token）
 *
 * spec 原文写 :8001 是历史遗留（早期 gateway 端口），实际 B 端 Web 走 admin:8080。
 * 此处按 ARCHITECTURE.md 路由归属表对齐到 admin:8080。
 */
export default {
  dev: {
    '/api/': {
      target: 'http://localhost:8080',
      changeOrigin: true,
    },
    '/share/': {
      target: 'http://localhost:8080',
      changeOrigin: true,
    },
  },
};
