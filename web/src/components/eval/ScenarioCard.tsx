import { Card, Dropdown, Tag, Tooltip } from 'antd';
import {
  CopyOutlined,
  DeleteOutlined,
  EditOutlined,
  MoreOutlined,
  PlayCircleOutlined,
} from '@ant-design/icons';
import type { MenuProps } from 'antd';
import type { FC } from 'react';
import { t } from '@/locales/zh-CN';

export interface ScenarioCardProps {
  scenario: API.EvalScenario;
  /** 最近一次运行的通过率（0-1），无运行则 undefined */
  lastPassRate?: number;
  selected?: boolean;
  onSelect?: () => void;
  onEdit?: () => void;
  onRun?: () => void;
  onDuplicate?: () => void;
  onDelete?: () => void;
}

/** 通过率 → Tag 颜色（绿 ≥0.8 / 橙 ≥0.5 / 红 <0.5） */
function passRateColor(rate: number): string {
  if (rate >= 0.8) return 'green';
  if (rate >= 0.5) return 'orange';
  return 'red';
}

/**
 * 评估场景卡片（ScenarioList 左侧用）。
 *
 * spec「ScenarioCard 字段」：name + 描述截断 + 最近通过率 Tag + 用例数 + 步骤数 + 操作下拉。
 */
const ScenarioCard: FC<ScenarioCardProps> = ({
  scenario,
  lastPassRate,
  selected,
  onSelect,
  onEdit,
  onRun,
  onDuplicate,
  onDelete,
}) => {
  const menuItems: MenuProps['items'] = [
    { key: 'edit', icon: <EditOutlined />, label: t.common.edit, onClick: (e) => { e.domEvent.stopPropagation(); onEdit?.(); } },
    { key: 'duplicate', icon: <CopyOutlined />, label: t.eval.duplicate, onClick: (e) => { e.domEvent.stopPropagation(); onDuplicate?.(); } },
    { key: 'delete', icon: <DeleteOutlined />, label: t.common.cancel, danger: true, onClick: (e) => { e.domEvent.stopPropagation(); onDelete?.(); } },
  ];

  return (
    <Card
      hoverable
      size="small"
      styles={{ body: { padding: 12 } }}
      style={selected ? { borderColor: '#1677FF', borderWidth: 2 } : undefined}
      onClick={onSelect}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
        <div style={{ flex: 1, minWidth: 0 }}>
          <div style={{ fontWeight: 600, fontSize: 14, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
            {scenario.name}
          </div>
          {scenario.description ? (
            <Tooltip title={scenario.description}>
              <div style={{ color: '#909399', fontSize: 12, marginTop: 2, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                {scenario.description}
              </div>
            </Tooltip>
          ) : null}
          <div style={{ marginTop: 8, display: 'flex', gap: 8, flexWrap: 'wrap' }}>
            {lastPassRate !== null && lastPassRate !== undefined ? (
              <Tag color={passRateColor(lastPassRate)}>
                {t.eval.lastPassRate}: {(lastPassRate * 100).toFixed(0)}%
              </Tag>
            ) : (
              <Tag>{t.eval.noRuns}</Tag>
            )}
            <Tag>{t.eval.testCaseCount.replace('{count}', String(scenario.var_sets.length || 1))}</Tag>
            <Tag>{t.eval.stepCount.replace('{count}', String(scenario.steps.length))}</Tag>
          </div>
        </div>
        <div style={{ display: 'flex', gap: 4 }}>
          <PlayCircleOutlined
            style={{ fontSize: 18, color: '#1677FF' }}
            onClick={(e) => { e.stopPropagation(); onRun?.(); }}
          />
          <Dropdown menu={{ items: menuItems }} trigger={['click']} placement="bottomRight">
            <MoreOutlined
              onClick={(e) => e.stopPropagation()}
              style={{ fontSize: 18, color: '#909399' }}
            />
          </Dropdown>
        </div>
      </div>
    </Card>
  );
};

export default ScenarioCard;
