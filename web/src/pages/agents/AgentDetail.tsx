import { PageContainer } from '@ant-design/pro-components';
import { Avatar, Button, Skeleton, Space, Tabs, Tag, App } from 'antd';
import { history, useParams, useLocation } from '@umijs/max';
import { useEffect, useState } from 'react';
import { useAgent, usePublishAgent, useDisableAgent, useArchiveAgent } from '@/services/api/agent';
import { useTeamDetail } from '@/services/api/team';
import ConfigTab from './tabs/ConfigTab';
import TestTab from './tabs/TestTab';
import ApiTab from './tabs/ApiTab';
import LogsTab from './tabs/LogsTab';
import EvalTab from './tabs/EvalTab';
import SettingsTab from './tabs/SettingsTab';
import { t } from '@/locales/zh-CN';

const STATUS_COLOR: Record<string, string> = {
  draft: 'default',
  published: 'green',
  disabled: 'orange',
  archived: 'purple',
};

/**
 * Agent 详情（/agents/:name/*）。
 *
 * 6 Tab：配置 / 测试 / API / 日志 / 评估 / 设置，按权限隐藏：
 * - 配置 / 日志 / 评估：read+ 或 Team Owner
 * - 测试：write+ 或 Team Owner
 * - API / 设置：admin 或 Team Owner
 *
 * Tab URL 同步：URL /agents/:name/{tab}，刷新保持；无权限 Tab 自动跳第一个有权限 Tab。
 * header 按钮：保存（ConfigTab 内）/ 发布 / 停用 / 归档（按 status 显隐）。
 */
const TAB_KEYS = ['config', 'test', 'api', 'logs', 'eval', 'settings'] as const;
type TabKey = (typeof TAB_KEYS)[number];

export default function AgentDetail() {
  const params = useParams<{ name: string; tid: string }>();
  const name = params.name!;
  const tid = params.tid!;
  const location = useLocation();
  const { message } = App.useApp();

  const { data: agent, isLoading } = useAgent(name);
  const { data: team } = useTeamDetail(agent?.team_id ?? '');
  const publishAgent = usePublishAgent(name);
  const disableAgent = useDisableAgent(name);
  const archiveAgent = useArchiveAgent(name);

  // 从 URL 解析当前 Tab
  const seg = location.pathname.split('/').pop() ?? 'config';
  const initialTab = (TAB_KEYS.includes(seg as TabKey) ? seg : 'config') as TabKey;
  const [activeTab, setActiveTab] = useState<TabKey>(initialTab);

  useEffect(() => {
    const s = location.pathname.split('/').pop() ?? 'config';
    if (TAB_KEYS.includes(s as TabKey)) setActiveTab(s as TabKey);
  }, [location.pathname]);

  const onTabChange = (key: string) => {
    setActiveTab(key as TabKey);
    history.push(`/teams/${tid}/agents/${name}/${key}`);
  };

  if (isLoading) return <Skeleton active paragraph={{ rows: 8 }} />;
  if (!agent) {
    return (
      <PageContainer header={{ title: 'Agent 不存在', breadcrumb: {} }}>
        <Tag>无权访问或 Agent 不存在</Tag>
      </PageContainer>
    );
  }

  // 权限：agent role 优先，Team Owner 短路为 admin
  const role = agent.current_user_role;
  const isOwner = team?.role === 'owner';
  const effectiveRole: API.AgentRole = isOwner ? 'admin' : role ?? 'read';
  const canWrite = effectiveRole === 'admin' || effectiveRole === 'write';
  const canAdmin = effectiveRole === 'admin';

  const handlePublish = async () => {
    try {
      const pub = await publishAgent.mutateAsync();
      if (pub.secret_key) {
        message.success('已发布，请在 API Tab 查看凭证');
      } else {
        message.success('已发布');
      }
    } catch {
      // 全局 onError 提示
    }
  };

  // 构建可见 Tab 列表
  const tabItems: Array<{ key: TabKey; label: string; children: React.ReactNode }> = [];
  tabItems.push({ key: 'config', label: '配置', children: <ConfigTab name={name} agent={agent} canWrite={canWrite} /> });
  if (canWrite) {
    tabItems.push({ key: 'test', label: '测试', children: <TestTab name={name} /> });
  }
  if (canAdmin) {
    tabItems.push({ key: 'api', label: 'API', children: <ApiTab name={name} /> });
  }
  tabItems.push({ key: 'logs', label: t.agentDetail.logs, children: <LogsTab name={name} tid={tid} /> });
  tabItems.push({ key: 'eval', label: t.agentDetail.eval, children: <EvalTab name={name} tid={tid} /> });
  if (canAdmin) {
    tabItems.push({ key: 'settings', label: t.agentDetail.settings, children: <SettingsTab name={name} agent={agent} tid={tid} /> });
  }

  // 直接访问无权限 Tab → 跳第一个有权限 Tab（config 始终可见，故首项必存在）
  const visibleKeys = tabItems.map((it) => it.key);
  if (!visibleKeys.includes(activeTab) && visibleKeys.length > 0) {
    const first = visibleKeys[0];
    if (first) onTabChange(first);
  }

  return (
    <PageContainer
      header={{
        title: (
          <Space>
            <Avatar src={agent.avatar || undefined} size={32}>
              {agent.name?.[0]?.toUpperCase()}
            </Avatar>
            <span>{agent.name}</span>
            <Tag color={STATUS_COLOR[agent.status]}>{agent.status}</Tag>
            <Tag color={agent.visibility === 'public' ? 'blue' : 'default'}>
              {agent.visibility === 'public' ? t.visibility.public : t.visibility.private}
            </Tag>
          </Space>
        ),
        breadcrumb: {},
      }}
      extra={
        <Space>
          {agent.status === 'draft' && canWrite && (
            <Button type="primary" loading={publishAgent.isPending} onClick={handlePublish}>
              发布
            </Button>
          )}
          {agent.status === 'published' && canAdmin && (
            <Button loading={disableAgent.isPending} onClick={() => disableAgent.mutate()}>
              停用
            </Button>
          )}
          {(agent.status === 'published' || agent.status === 'disabled') && canAdmin && (
            <Button loading={archiveAgent.isPending} onClick={() => archiveAgent.mutate()}>
              归档
            </Button>
          )}
        </Space>
      }
    >
      <Tabs activeKey={activeTab} onChange={onTabChange} items={tabItems} />
    </PageContainer>
  );
}
