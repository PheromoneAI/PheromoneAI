import { Spin, App } from 'antd';
import { history, useModel } from '@umijs/max';
import { useEffect, useRef, useState } from 'react';
import { setJWT } from '@/utils/jwt';
import { t } from '@/locales/zh-CN';

/**
 * OIDC 回调页（独立页，layout: false）。
 *
 * 后端 /api/auth/github/callback 处理 OAuth code，签发 JWT 后重定向到
 * /auth/callback?token=<jwt>。
 *
 * 前端依序（spec: 登录与 OIDC 回调流程）：
 * 1. 提取 token → setJWT 持久化
 * 2. fetch /api/auth/me 拿 user info 写入 initialState
 * 3. fetch /api/onboarding 判断 has_team
 * 4. has_team=true → /teams；false → /onboarding
 *
 * 注意：token 走 URL query 是 v0.1 权衡（内部使用 + HTTPS），v0.2 改 httpOnly cookie。
 */
export default function AuthCallback() {
  const { setInitialState } = useModel('@@initialState');
  const { message } = App.useApp();
  const startedRef = useRef(false);
  const [error, setError] = useState(false);

  useEffect(() => {
    if (startedRef.current) return;
    startedRef.current = true;

    (async () => {
      const params = new URLSearchParams(location.search);
      const token = params.get('token');
      if (!token) {
        setError(true);
        message.error(t.authCallback.failed);
        history.replace('/login');
        return;
      }

      setJWT(token);

      // /api/auth/me + /api/onboarding 都带 JWT（原生 fetch，不走 Umi request）
      const authHeaders = { Authorization: `Bearer ${token}` };
      try {
        const meRes = await fetch('/api/auth/me', { headers: authHeaders });
        if (!meRes.ok) throw new Error('me');
        const user = (await meRes.json()) as API.CurrentUser;

        const obRes = await fetch('/api/onboarding', { headers: authHeaders });
        const onboarding = obRes.ok
          ? ((await obRes.json()) as API.OnboardingResponse)
          : { has_team: true };

        setInitialState((s) => ({ ...s, currentUser: user }));

        history.replace(onboarding.has_team ? '/teams' : '/onboarding');
      } catch {
        setError(true);
        message.error(t.authCallback.failed);
        setJWT(null);
        history.replace('/login');
      }
    })();
  }, [setInitialState, message]);

  return (
    <div
      style={{
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        minHeight: '100vh',
        background: '#F5F7FA',
      }}
    >
      <Spin size="large" tip={error ? t.authCallback.failed : t.authCallback.loading}>
        <div style={{ width: 200, height: 60 }} />
      </Spin>
    </div>
  );
}
