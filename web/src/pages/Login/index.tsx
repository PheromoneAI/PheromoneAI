import { App, Button, Form, Input } from 'antd';
import { GithubOutlined } from '@ant-design/icons';
import { history, useModel } from '@umijs/max';
import { useEffect, useState } from 'react';
import { setJWT } from '@/utils/jwt';
import { t } from '@/locales/zh-CN';

/**
 * 登录页（独立页，layout: false）。
 *
 * Apple 浅色风格：浅灰渐变背景 + 白色细边框大圆角卡片 + 极简文字 logo +
 * 胶囊主按钮。主登录方式为用户名密码（POST /api/auth/login，依赖
 * add-password-auth 后端），GitHub OIDC 作圆形次级按钮。
 *
 * 密码登录成功后走与 OIDC 回调（AuthCallback）相同的路径：
 * setJWT → /api/auth/me → /api/onboarding → 按 has_team 跳转。
 * 已登录用户访问 /login 自动跳 /teams。
 */
export default function Login() {
  const { initialState, setInitialState } = useModel('@@initialState');
  const { message } = App.useApp();
  const [submitting, setSubmitting] = useState(false);

  // 已登录 → 跳 /teams（spec: 已登录访问 /login 自动 redirect）
  useEffect(() => {
    if (initialState?.currentUser) {
      history.replace('/teams');
    }
  }, [initialState?.currentUser]);

  const handleGithubLogin = () => {
    const redirect =
      new URLSearchParams(location.search).get('redirect') || '/teams';
    window.location.href = `/api/auth/github/start?redirect=${encodeURIComponent(
      redirect,
    )}`;
  };

  // 密码登录：POST /api/auth/login → 成功走 setJWT + /api/auth/me +
  // /api/onboarding 跳转（与 AuthCallback 一致）；401 显示「用户名或密码错误」
  const handlePasswordLogin = async (vals: {
    username: string;
    password: string;
  }) => {
    setSubmitting(true);
    try {
      const res = await fetch('/api/auth/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(vals),
      });

      // 401 / 其它失败统一提示「用户名或密码错误」（不区分用户不存在/密码错/未设密码）
      if (!res.ok) {
        message.error(t.login.invalidCredentials);
        return;
      }

      const { token } = (await res.json()) as { token: string };
      setJWT(token);

      const authHeaders = { Authorization: `Bearer ${token}` };
      const meRes = await fetch('/api/auth/me', { headers: authHeaders });
      if (!meRes.ok) throw new Error('me');
      const user = (await meRes.json()) as API.CurrentUser;

      const obRes = await fetch('/api/onboarding', { headers: authHeaders });
      const onboarding = obRes.ok
        ? ((await obRes.json()) as API.OnboardingResponse)
        : { has_team: true };

      setInitialState((s) => ({ ...s, currentUser: user }));
      message.success(t.login.success);

      const redirect =
        new URLSearchParams(location.search).get('redirect') || undefined;
      history.replace(
        redirect ?? (onboarding.has_team ? '/teams' : '/onboarding'),
      );
    } catch {
      message.error(t.login.invalidCredentials);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      style={{
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        minHeight: '100vh',
        padding: 24,
        // 浅灰渐变背景（Apple 风格）
        background: 'linear-gradient(180deg, #f5f7fa 0%, #eef1f6 100%)',
      }}
    >
      <div
        style={{
          width: 380,
          maxWidth: '100%',
          boxSizing: 'border-box',
          padding: '40px 32px 32px',
          background: '#fff',
          border: '1px solid #e5e7eb',
          borderRadius: 20,
          boxShadow: '0 4px 24px rgba(0, 0, 0, 0.06)',
        }}
      >
        {/* 极简文字 logo */}
        <div style={{ textAlign: 'center', marginBottom: 28 }}>
          <div
            style={{
              fontSize: 22,
              fontWeight: 600,
              color: '#111827',
              letterSpacing: 0.5,
            }}
          >
            {t.app.name}
          </div>
          <div style={{ marginTop: 6, fontSize: 13, color: '#6b7280' }}>
            {t.login.subtitle}
          </div>
        </div>

        <Form<{ username: string; password: string }>
          layout="vertical"
          onFinish={handlePasswordLogin}
          requiredMark={false}
        >
          <Form.Item
            label={t.login.username}
            name="username"
            rules={[{ required: true, message: t.login.usernamePlaceholder }]}
          >
            <Input
              size="large"
              placeholder={t.login.usernamePlaceholder}
              autoComplete="username"
            />
          </Form.Item>
          <Form.Item
            label={t.login.password}
            name="password"
            rules={[{ required: true, message: t.login.passwordPlaceholder }]}
          >
            <Input.Password
              size="large"
              placeholder={t.login.passwordPlaceholder}
              autoComplete="current-password"
            />
          </Form.Item>
          <Button
            type="primary"
            htmlType="submit"
            size="large"
            block
            loading={submitting}
            style={{
              marginTop: 8,
              borderRadius: 980,
              background: '#0a84ff',
              border: 'none',
              fontWeight: 500,
            }}
          >
            {t.login.submit}
          </Button>
        </Form>

        {/* 「或使用以下方式」分隔 */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            margin: '24px 0 16px',
            color: '#9ca3af',
            fontSize: 12,
          }}
        >
          <span style={{ flex: 1, height: 1, background: '#e5e7eb' }} />
          <span style={{ padding: '0 12px' }}>{t.login.orDivider}</span>
          <span style={{ flex: 1, height: 1, background: '#e5e7eb' }} />
        </div>

        {/* GitHub 圆形次级按钮（44px 圆，白底细边框） */}
        <div style={{ display: 'flex', justifyContent: 'center' }}>
          <Button
            shape="circle"
            size="large"
            icon={<GithubOutlined />}
            onClick={handleGithubLogin}
            style={{
              width: 44,
              height: 44,
              minWidth: 44,
              background: '#fff',
              border: '1px solid #e5e7eb',
              color: '#374151',
            }}
          />
        </div>
      </div>
    </div>
  );
}
