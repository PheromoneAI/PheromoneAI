import { Button, Input, Table, Tooltip } from 'antd';
import { DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import type { FC } from 'react';
import { t } from '@/locales/zh-CN';
import { extractVarNames } from './constants';

interface VarSetTableProps {
  steps: API.StepDef[];
  varSets: Record<string, unknown>[];
  onChange: (varSets: Record<string, unknown>[]) => void;
}

/**
 * 变量集表格：列从 steps 的 {{var}} 占位符动态提取，行 = 一个测试用例。
 *
 * design「VarSetTable 动态列」+ spec「步骤动态列提取」。v0.1 用 antd Table
 * + 受控 Input 单元格（不引 EditableProTable，避免 pro-components 表格在
 * 测试环境的复杂度，且信息密度 middle）。
 */
const VarSetTable: FC<VarSetTableProps> = ({ steps, varSets, onChange }) => {
  const varNames = extractVarNames(steps);

  const updateCell = (rowIdx: number, varName: string, value: string) => {
    const next = varSets.map((row, i) =>
      i === rowIdx ? { ...row, [varName]: value } : row,
    );
    onChange(next);
  };

  const addRow = () => {
    const empty: Record<string, unknown> = {};
    varNames.forEach((n) => (empty[n] = ''));
    onChange([...varSets, empty]);
  };

  const removeRow = (idx: number) => {
    onChange(varSets.filter((_, i) => i !== idx));
  };

  const columns = [
    ...varNames.map((name) => ({
      title: (
        <Tooltip title={t.eval.varPlaceholderHint}>
          <span>{name}</span>
        </Tooltip>
      ),
      dataIndex: name,
      width: 160,
      render: (val: unknown, _row: Record<string, unknown>, idx: number) => (
        <Input
          value={typeof val === 'string' ? val : val === null || val === undefined ? '' : String(val)}
          onChange={(e) => updateCell(idx, name, e.target.value)}
          size="middle"
        />
      ),
    })),
    {
      title: t.common.operations,
      key: '__op',
      width: 80,
      render: (_v: unknown, _row: Record<string, unknown>, idx: number) => (
        <Button
          size="small"
          icon={<DeleteOutlined />}
          danger
          onClick={() => removeRow(idx)}
        />
      ),
    },
  ];

  if (varNames.length === 0) {
    return (
      <div style={{ color: '#909399', fontSize: 13, padding: 8 }}>
        {t.eval.varPlaceholderHint}
      </div>
    );
  }

  return (
    <div>
      <Table
        size="middle"
        rowKey={(_row, idx) => String(idx)}
        dataSource={varSets}
        columns={columns}
        pagination={false}
        bordered
      />
      <Button
        type="dashed"
        icon={<PlusOutlined />}
        onClick={addRow}
        style={{ marginTop: 12 }}
      >
        {t.eval.testCase}
      </Button>
    </div>
  );
};

export default VarSetTable;
