// JWT 持久化工具：读写 localStorage 中的访问令牌。
//
// 从 src/app.tsx 拆出，避免作为 Umi 运行时配置 export 被插件管理器校验
// （getJWT/setJWT 不在 Umi 的 validKeys 白名单，dev 渲染时会报
// "register failed, invalid key"）。app.tsx 只应 export 合法运行时 key
// （getInitialState / layout / request / rootContainer）。

// JWT 在 localStorage 的 key
const JWT_STORAGE_KEY = 'pheromoneai_jwt';

/** 读取本地 JWT（request 拦截器 + useSSE 共用） */
export function getJWT(): string | null {
  return localStorage.getItem(JWT_STORAGE_KEY);
}

/** 写入 / 清除 JWT（登录回调 / 401 时调用） */
export function setJWT(token: string | null): void {
  if (token) {
    localStorage.setItem(JWT_STORAGE_KEY, token);
  } else {
    localStorage.removeItem(JWT_STORAGE_KEY);
  }
}
