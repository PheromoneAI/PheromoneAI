import { PageContainer } from '@ant-design/pro-components';
import { App, Button, Card, Col, Row, Spin } from 'antd';
import {
  PlusOutlined,
  TeamOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { history } from '@umijs/max';
import { useState } from 'react';
import CreateTeamModal from '@/components/team/CreateTeamModal';
import { useOnboarding } from '@/services/api/onboarding';
import { useQueryClient } from '@tanstack/react-query';
import { t } from '@/locales/zh-CN';

/**
 * Onboarding 引导页。
 *
 * 已登录但无 Team 的用户落在此页。两个选项：
 * - 创建你的第一个 Team（打开 CreateTeamModal，成功后跳 /teams/{tid}）
 * - 等待邀请（说明文字 + 「已加入，刷新」按钮重调 /api/onboarding）
 *
 * 若用户其实已有 Team（直接访问 /onboarding），自动跳 /teams。
 */
export default function Onboarding() {
  const { message } = App.useApp();
  const qc = useQueryClient();
  const [modalOpen, setModalOpen] = useState(false);
  const onboarding = useOnboarding();

  // 已有 Team 却落到此页 → 跳 /teams
  if (onboarding.data?.has_team) {
    history.replace('/teams');
  }

  const handleRefresh = async () => {
    await qc.invalidateQueries({ queryKey: ['onboarding'] });
    const data = qc.getQueryData<API.OnboardingResponse>(['onboarding']);
    if (data?.has_team) {
      message.success('已加入 Team');
      history.replace('/teams');
    } else {
      message.info('暂未加入任何 Team');
    }
  };

  return (
    <PageContainer header={{ title: t.onboarding.title, breadcrumb: {} }}>
      <Spin spinning={onboarding.isLoading}>
        <p style={{ color: '#909399', marginBottom: 24 }}>
          {t.onboarding.subtitle}
        </p>
        <Row gutter={24}>
          <Col xs={24} md={12}>
            <Card
              hoverable
              styles={{ body: { padding: 24, minHeight: 160 } }}
              onClick={() => setModalOpen(true)}
            >
              <div style={{ display: 'flex', gap: 16, alignItems: 'flex-start' }}>
                <PlusOutlined style={{ fontSize: 28, color: '#1677FF' }} />
                <div>
                  <h3 style={{ margin: '0 0 8px' }}>{t.onboarding.createTitle}</h3>
                  <p style={{ color: '#909399', margin: 0 }}>
                    {t.onboarding.createDesc}
                  </p>
                  <Button
                    type="primary"
                    icon={<TeamOutlined />}
                    style={{ marginTop: 16 }}
                  >
                    {t.onboarding.createBtn}
                  </Button>
                </div>
              </div>
            </Card>
          </Col>
          <Col xs={24} md={12}>
            <Card styles={{ body: { padding: 24, minHeight: 160 } }}>
              <div style={{ display: 'flex', gap: 16, alignItems: 'flex-start' }}>
                <TeamOutlined style={{ fontSize: 28, color: '#909399' }} />
                <div>
                  <h3 style={{ margin: '0 0 8px' }}>{t.onboarding.inviteTitle}</h3>
                  <p style={{ color: '#909399', margin: '0 0 16px' }}>
                    {t.onboarding.inviteDesc}
                  </p>
                  <Button icon={<ReloadOutlined />} onClick={handleRefresh}>
                    {t.onboarding.refreshBtn}
                  </Button>
                </div>
              </div>
            </Card>
          </Col>
        </Row>
      </Spin>

      <CreateTeamModal
        open={modalOpen}
        onOpenChange={setModalOpen}
        onSuccess={(team) => history.replace(`/teams/${team.team_id}`)}
      />
    </PageContainer>
  );
}
