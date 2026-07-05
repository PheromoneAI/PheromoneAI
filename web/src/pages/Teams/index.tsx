import { App, Button, Empty, Skeleton } from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import { useState } from 'react';
import PageContainer from '@/components/PageContainer';
import TeamCard from '@/components/team/TeamCard';
import CreateTeamModal from '@/components/team/CreateTeamModal';
import { useTeamList } from '@/services/api/team';
import { history } from '@umijs/max';
import { t } from '@/locales/zh-CN';

/**
 * Team 列表页（/teams）。
 *
 * ProPageContainer + ProList 卡片，数据源 useTeamList（GET /api/teams，当前
 * 用户所属 Team）。顶部「创建 Team」按钮（任意用户可见，不需权限）。
 */
export default function TeamList() {
  const { message } = App.useApp();
  const [modalOpen, setModalOpen] = useState(false);
  const { data: teams, isLoading } = useTeamList();

  return (
    <PageContainer>
      <div style={{ marginBottom: 16 }}>
        <Button
          type="primary"
          icon={<PlusOutlined />}
          onClick={() => setModalOpen(true)}
        >
          {t.team.create}
        </Button>
      </div>

      {isLoading ? (
        <Skeleton active paragraph={{ rows: 4 }} />
      ) : !teams || teams.length === 0 ? (
        <Empty description={t.common.empty}>
          <Button type="primary" onClick={() => setModalOpen(true)}>
            {t.team.create}
          </Button>
        </Empty>
      ) : (
        <div
          style={{
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fill, minmax(280px, 1fr))',
            gap: 16,
          }}
        >
          {teams.map((team) => (
            <TeamCard key={team.team_id} team={team} />
          ))}
        </div>
      )}

      <CreateTeamModal
        open={modalOpen}
        onOpenChange={setModalOpen}
        onSuccess={(team) => {
          message.success(t.team.createSuccess);
          history.push(`/teams/${team.team_id}`);
        }}
      />
    </PageContainer>
  );
}
