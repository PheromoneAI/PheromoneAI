import { useMemo } from 'react';
import { Select, Switch, Tooltip, Space, Typography } from 'antd';
import { useSkillList } from '@/services/api/skill';
import { useMCPList } from '@/services/api/mcp';
import { t } from '@/locales/zh-CN';

/**
 * Agent 能力选择器：tool_groups / skills / mcp_servers 三个多选。
 *
 * mode:
 * - 'create'：只显示 tool_groups（创建向导不选 skill/mcp，后绑）
 * - 'edit'：全显（配置 Tab 绑定 skill/mcp）
 *
 * 三态语义（对齐 agents.tool_groups nullable + agent_skills/agent_mcp_servers）：
 * - 「继承全部」开关 ON（默认）：不传字段 = 继承所有可用能力（tool_groups=null）
 * - 开关 OFF + 留空：[] = 全部禁用
 * - 开关 OFF + 选中若干：[...] = 仅指定
 *
 * value 用 skill_id / mcp_server_id（保存绑定端点要 id 数组）。
 * 下拉过滤 status='published' AND enabled=true（spec: 仅可绑定已发布且上架项）。
 *
 * 数据源：
 * - tool_groups：v0.1 hardcode builtin ['web','file']（后端无 list 端点）
 * - skills：GET /api/skills（默认 published AND enabled）
 * - mcp_servers：GET /api/mcp-servers（默认 published AND enabled）
 */

const BUILTIN_TOOL_GROUPS = ['web', 'file'];

interface CapabilitiesValue {
  tool_groups?: string[];
  /** skill_id 数组 */
  skills?: string[];
  /** mcp_server_id 数组 */
  mcp_servers?: string[];
  /** tool_groups 是否继承全部（true 时 tool_groups 字段不提交） */
  tool_groups_all?: boolean;
}

interface CapabilitiesSelectorProps {
  value?: CapabilitiesValue;
  onChange?: (value: CapabilitiesValue) => void;
  /** 'create' 只显 tool_groups；'edit' 全显（默认 edit） */
  mode?: 'create' | 'edit';
}

export default function CapabilitiesSelector({
  value,
  onChange,
  mode = 'edit',
}: CapabilitiesSelectorProps) {
  const { data: skills } = useSkillList();
  const { data: mcps } = useMCPList();

  const val = value ?? { tool_groups_all: true };
  const inheritAll = val.tool_groups_all !== false;

  // 仅可绑定 published AND enabled 项
  const skillOptions = useMemo(
    () =>
      (skills ?? [])
        .filter((s) => s.enabled && s.status === 'published')
        .map((s) => ({ label: `${s.name}（${s.description || s.source}）`, value: s.skill_id })),
    [skills],
  );
  const mcpOptions = useMemo(
    () =>
      (mcps ?? [])
        .filter((m) => m.enabled && m.status === 'published')
        .map((m) => ({ label: `${m.name}（${m.transport_type}）`, value: m.mcp_server_id })),
    [mcps],
  );
  const toolGroupOptions = useMemo(
    () => BUILTIN_TOOL_GROUPS.map((g) => ({ label: g, value: g })),
    [],
  );

  const update = (patch: Partial<CapabilitiesValue>) => {
    onChange?.({ ...val, ...patch });
  };

  return (
    <Space orientation="vertical" style={{ width: '100%' }} size="middle">
      {/* tool_groups */}
      <div>
        <Space align="center" style={{ marginBottom: 4 }}>
          <Typography.Text strong>{t.agentDetail.toolGroups}</Typography.Text>
          <Tooltip title={t.agentDetail.toolGroupsTooltip}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {t.agentDetail.inheritAll}
            </Typography.Text>
          </Tooltip>
          <Switch
            size="small"
            checked={inheritAll}
            onChange={(checked) => update({ tool_groups_all: checked })}
          />
        </Space>
        {!inheritAll && (
          <Select
            mode="multiple"
            placeholder={t.agentDetail.toolGroupsPlaceholder}
            style={{ width: '100%' }}
            value={val.tool_groups ?? []}
            onChange={(v) => update({ tool_groups: v })}
            options={toolGroupOptions}
          />
        )}
      </div>

      {/* skills / mcp_servers：仅 edit 模式显示（create 向导不选，后绑） */}
      {mode === 'edit' ? (
        <>
          <div>
            <Typography.Text strong style={{ marginBottom: 4, display: 'block' }}>
              {t.agentDetail.skills}
            </Typography.Text>
            <Select
              mode="multiple"
              placeholder={t.agentDetail.skillsPlaceholder}
              style={{ width: '100%' }}
              value={val.skills ?? []}
              onChange={(v) => update({ skills: v })}
              options={skillOptions}
              allowClear
            />
          </div>

          <div>
            <Typography.Text strong style={{ marginBottom: 4, display: 'block' }}>
              {t.agentDetail.mcpServers}
            </Typography.Text>
            <Select
              mode="multiple"
              placeholder={t.agentDetail.mcpServersPlaceholder}
              style={{ width: '100%' }}
              value={val.mcp_servers ?? []}
              onChange={(v) => update({ mcp_servers: v })}
              options={mcpOptions}
              allowClear
            />
          </div>
        </>
      ) : null}
    </Space>
  );
}
