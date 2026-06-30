import { LoginForm, ProFormText } from '@ant-design/pro-components';
import { App, Alert, Button } from 'antd';
import { GithubOutlined } from '@ant-design/icons';
import { useNavigate, useModel } from '@umijs/max';
import { useEffect } from 'react';
import { setJWT } from '@/utils/jwt';
import { t } from '@/locales/zh-CN';

/**
 * 登录页（独立页，layout: false）。
 *
 * v0.1 登录走 GitHub OIDC：点击 → /api/auth/github/start → 后端回调带 JWT 回
 * /auth/callback?token=<jwt>。
 *
 * 开发态保留 JWT 直填入口（mock / 本地调试，无后端时用）。
 * 已登录用户访问 /login 自动跳 /teams。
 */
export default function Login() {
  const navigate = useNavigate();
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');

  // 已登录 → 跳 /teams（spec: 已登录访问 /login 自动 redirect）
  useEffect(() => {
    if (initialState?.currentUser) {
      navigate('/teams', { replace: true });
    }
  }, [initialState?.currentUser, navigate]);

  const handleGithubLogin = () => {
    const redirect =
      new URLSearchParams(location.search).get('redirect') || '/teams';
    window.location.href = `/api/auth/github/start?redirect=${encodeURIComponent(
      redirect,
    )}`;
  };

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
      <div style={{ width: 380 }}>
        <LoginForm<API.CurrentUser>
          title={t.app.name}
          subTitle={t.app.subtitle}
          onFinish={async (vals) => {
            // 开发态：直接把填入的 token 当 JWT 存（仅 mock / 本地调试）
            if (vals.user_id) {
              setJWT(vals.user_id);
              message.success(t.login.success);
              const redirect =
                new URLSearchParams(location.search).get('redirect') ||
                '/teams';
              navigate(redirect);
              return true;
            }
            return false;
          }}
        >
          <Alert
            type="info"
            showIcon
            style={{ marginBottom: 24 }}
            message={t.login.devHint}
          />
          <Button
            type="primary"
            size="large"
            block
            icon={<GithubOutlined />}
            onClick={handleGithubLogin}
            style={{ marginBottom: 24 }}
          >
            {t.login.github}
          </Button>
          <ProFormText
            name="user_id"
            placeholder={t.login.devPlaceholder}
            fieldProps={{ size: 'large' }}
          />
        </LoginForm>
      </div>
    </div>
  );
}
