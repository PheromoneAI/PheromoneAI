import { LoginForm, ProFormText } from '@ant-design/pro-components';
import { App, Alert } from 'antd';
import { useNavigate } from '@umijs/max';
import { setJWT } from '@/app';

/**
 * 登录页（独立页，layout: false）。
 *
 * v0.1 登录走 GitHub OIDC，后端 /api/auth/github/start 跳转。
 * 此页提供「使用 GitHub 登录」按钮 + 开发态 JWT 直填入口（mock 用）。
 */
export default function Login() {
  const navigate = useNavigate();
  const { message } = App.useApp();

  const handleGithubLogin = () => {
    // 跳后端 OIDC 启动端点，回调会带 JWT 回前端
    const redirect = new URLSearchParams(location.search).get('redirect') || '/';
    window.location.href = `/api/auth/github/start?redirect=${encodeURIComponent(redirect)}`;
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
      <div style={{ width: 360 }}>
        <LoginForm<API.CurrentUser>
          title="agentmesh"
          subTitle="单公司内的 Agent 孵化平台"
          onFinish={async (vals) => {
            // 开发态：直接把填入的 token 当 JWT 存（仅 mock / 本地调试）
            if (vals.user_id) {
              setJWT(vals.user_id);
              message.success('登录成功');
              const redirect = new URLSearchParams(location.search).get('redirect') || '/';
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
            message="生产环境请使用 GitHub 登录"
          />
          <ProFormText
            name="user_id"
            placeholder="开发态：粘贴 JWT 或用户标识"
            fieldProps={{ size: 'large' }}
          />
          <div style={{ marginBottom: 24 }}>
            <a
              onClick={handleGithubLogin}
              style={{ display: 'block', textAlign: 'center' }}
            >
              使用 GitHub 登录 →
            </a>
          </div>
        </LoginForm>
      </div>
    </div>
  );
}
