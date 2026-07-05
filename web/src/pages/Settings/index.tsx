import { PageContainer } from '@ant-design/pro-components';
import { App, Button, Card, Form, Input, Space } from 'antd';
import { useModel } from '@umijs/max';
import { useState } from 'react';
import AvatarUploader from '@/components/AvatarUploader';
import { api } from '@/services/api/client';
import { t } from '@/locales/zh-CN';

/** 从 mutateAsync 抛出的错误里取后端 error code（兼容 umi request err.data 与 axios err.response.data）。 */
function errorCode(err: unknown): string | undefined {
  const e = err as { data?: API.ErrorResponse; response?: { data?: API.ErrorResponse } };
  return e?.data?.error ?? e?.response?.data?.error;
}

/**
 * 用户设置页（/settings，hideInMenu）。
 *
 * 三个区块，统一走 PATCH /api/auth/me：
 * 1. 换头像：AvatarUploader → { avatar }（依赖 add-avatar-uploads）
 * 2. 设/改用户名密码：{ username, password }，409 username_taken → "用户名已被占用"
 * 3. 改显示名：{ display_name }
 *
 * 成功后调 fetchUserInfo 刷新 initialState.currentUser。
 */
export default function Settings() {
  const { initialState, setInitialState } = useModel('@@initialState');
  const { message } = App.useApp();
  const currentUser = initialState?.currentUser;

  const [avatarForm] = Form.useForm<{ avatar?: string }>();
  const [accountForm] = Form.useForm<{ username?: string; password?: string }>();
  const [profileForm] = Form.useForm<{ display_name?: string }>();
  const [savingAccount, setSavingAccount] = useState(false);
  const [savingProfile, setSavingProfile] = useState(false);

  const refreshUser = async () => {
    const user = await initialState?.fetchUserInfo?.();
    if (user) {
      setInitialState((s) => ({ ...s, currentUser: user }));
    }
  };

  // 换头像：AvatarUploader 上传成功后立即 PATCH
  const handleAvatarChange = async (avatar: string) => {
    try {
      await api.patch('/api/auth/me', { avatar });
      message.success(t.settings.avatarSuccess);
      await refreshUser();
    } catch {
      // 全局拦截器已提示
    }
  };

  // 设/改用户名密码
  const handleAccountSave = async () => {
    const values = await accountForm.validateFields();
    const body: Record<string, string> = {};
    if (values.username !== undefined && values.username !== '') body.username = values.username;
    if (values.password) body.password = values.password;
    if (Object.keys(body).length === 0) {
      message.info('未做修改');
      return;
    }
    setSavingAccount(true);
    try {
      await api.patch('/api/auth/me', body);
      message.success(t.settings.accountSuccess);
      accountForm.setFieldValue('password', undefined);
      await refreshUser();
    } catch (err) {
      if (errorCode(err) === 'username_taken') {
        accountForm.setFields([
          { name: 'username', errors: [t.settings.usernameTaken] },
        ]);
      }
    } finally {
      setSavingAccount(false);
    }
  };

  // 改显示名
  const handleProfileSave = async () => {
    const values = await profileForm.validateFields();
    setSavingProfile(true);
    try {
      await api.patch('/api/auth/me', { display_name: values.display_name });
      message.success(t.settings.profileSuccess);
      await refreshUser();
    } catch {
      // 全局拦截器已提示
    } finally {
      setSavingProfile(false);
    }
  };

  return (
    <PageContainer header={{ title: t.settings.title, breadcrumb: {} }}>
      <Space orientation="vertical" size="large" style={{ width: '100%', maxWidth: 560 }}>
        {/* 换头像 */}
        <Card title={t.settings.avatarSection} size="small">
          <Form form={avatarForm} layout="vertical" initialValues={{ avatar: currentUser?.avatar_url }}>
            <Form.Item name="avatar" extra={t.settings.avatarHint}>
              <AvatarUploader
                shape="circle"
                value={currentUser?.avatar_url}
                onChange={handleAvatarChange}
              />
            </Form.Item>
          </Form>
        </Card>

        {/* 设/改用户名密码 */}
        <Card title={t.settings.accountSection} size="small">
          <Form
            form={accountForm}
            layout="vertical"
            initialValues={{ username: currentUser?.username }}
          >
            <div style={{ color: '#8c8c8c', marginBottom: 16, fontSize: 13 }}>
              {t.settings.accountHint}
            </div>
            <Form.Item
              name="username"
              label={t.settings.username}
              rules={[
                {
                  pattern: /^[a-zA-Z0-9_]{4,32}$/,
                  message: t.settings.usernamePlaceholder,
                },
              ]}
            >
              <Input placeholder={t.settings.usernamePlaceholder} autoComplete="username" />
            </Form.Item>
            <Form.Item
              name="password"
              label={t.settings.password}
              extra={t.settings.passwordHint}
              rules={[{ min: 8, message: t.settings.passwordPlaceholder }]}
            >
              <Input.Password placeholder={t.settings.passwordPlaceholder} autoComplete="new-password" />
            </Form.Item>
            <Button type="primary" loading={savingAccount} onClick={handleAccountSave}>
              {t.common.save}
            </Button>
          </Form>
        </Card>

        {/* 改显示名 */}
        <Card title={t.settings.profileSection} size="small">
          <Form
            form={profileForm}
            layout="vertical"
            initialValues={{ display_name: currentUser?.display_name }}
          >
            <Form.Item name="display_name" label={t.settings.displayName}>
              <Input placeholder={t.settings.displayNamePlaceholder} />
            </Form.Item>
            <Button type="primary" loading={savingProfile} onClick={handleProfileSave}>
              {t.common.save}
            </Button>
          </Form>
        </Card>
      </Space>
    </PageContainer>
  );
}
