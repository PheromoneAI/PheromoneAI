import { useMemo } from 'react';
import { Select, Switch, Tooltip, Space, Typography } from 'antd';
import { useSkillList } from '@/services/api/skill';
import { useMCPList } from '@/services/api/mcp';
import { t } from '@/locales/zh-CN';

/**
 * Agent 能力选择器：tool_groups / skills / mcp_servers 三个多选。
 *
 * 三态语义（对齐 agents.tool_groups nullable + agent_skills/agent_mcp_servers）：
 * - 「继承全部」开关 ON（默认）：不传字段 = 继承所有可用能力（tool_groups=null）
 * - 开关 OFF + 留空：[] = 全部禁用
 * - 开关 OFF + 选中若干：[...] = 仅指定
 *
 * 数据源：
 * - tool_groups：v0.1 hardcode builtin ['web','file']（后端无 list 端点，task 6.1）
 * - skills：GET /api/skills
 * - mcp_servers：GET /api/mcp-servers
 */

const BUILTIN_TOOL_GROUPS = ['web', 'file'];

interface CapabilitiesValue {
  tool_groups?: string[];
  skills?: string[];
  mcp_servers?: string[];
  /** tool_groups 是否继承全部（true 时 tool_groups 字段不提交） */
  tool_groups_all?: boolean;
}

interface CapabilitiesSelectorProps {
  value?: CapabilitiesValue;
  onChange?: (value: CapabilitiesValue) => void;
}

export default function CapabilitiesSelector({
  value,
  onChange,
}: CapabilitiesSelectorProps) {
  const { data: skills } = useSkillList();
  const { data: mcps } = useMCPList();

  const val = value ?? { tool_groups_all: true };
  const inheritAll = val.tool_groups_all !== false;

  const skillOptions = useMemo(
    () =>
      (skills ?? [])
        .filter((s) => s.enabled)
        .map((s) => ({ label: `${s.name}（${s.description || s.source}）`, value: s.name })),
    [skills],
  );
  const mcpOptions = useMemo(
    () =>
      (mcps ?? [])
        .filter((m) => m.enabled)
        .map((m) => ({ label: `${m.name}（${m.transport_type}）`, value: m.name })),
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
    <Space direction="vertical" style={{ width: '100%' }} size="middle">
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

      {/* skills */}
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

      {/* mcp_servers */}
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
    </Space>
  );
}
