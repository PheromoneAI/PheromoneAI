import { Collapse, Tag, Typography } from 'antd';
import type { FC } from 'react';

interface ToolCall {
  tool: string;
  input?: unknown;
  output?: unknown;
  status: 'loading' | 'success' | 'error';
}

interface ToolCallCardProps {
  calls: ToolCall[];
}

const STATUS_TAG: Record<ToolCall['status'], { color: string; text: string }> = {
  loading: { color: 'blue', text: '调用中' },
  success: { color: 'green', text: '完成' },
  error: { color: 'red', text: '失败' },
};

function pretty(v: unknown): string {
  if (v === undefined || v === null) return '';
  if (typeof v === 'string') return v;
  try {
    return JSON.stringify(v, null, 2);
  } catch {
    return String(v);
  }
}

/**
 * 工具调用折叠卡片（ChatWindow assistant 气泡内嵌）。
 *
 * v0.1 用文字图标 "[Tool]" 避免 emoji（spec 9.2）。
 * 展开后两栏：input / output（JSON 渲染）。
 */
const ToolCallCard: FC<ToolCallCardProps> = ({ calls }) => {
  if (calls.length === 0) return null;
  return (
    <div style={{ marginTop: 8 }}>
      <Collapse
        size="small"
        items={calls.map((c, i) => ({
          key: i,
          label: (
            <span>
              <span style={{ color: '#909399', marginRight: 6 }}>[Tool]</span>
              调用 {c.tool}
              <Tag color={STATUS_TAG[c.status].color} style={{ marginLeft: 8 }}>
                {STATUS_TAG[c.status].text}
              </Tag>
            </span>
          ),
          children: (
            <div>
              {c.input !== undefined && (
                <div style={{ marginBottom: 8 }}>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    Input
                  </Typography.Text>
                  <pre
                    style={{
                      background: '#F5F7FA',
                      padding: 8,
                      borderRadius: 4,
                      fontSize: 12,
                      margin: '4px 0 0',
                      maxHeight: 200,
                      overflow: 'auto',
                    }}
                  >
                    {pretty(c.input)}
                  </pre>
                </div>
              )}
              {c.output !== undefined && (
                <div>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    Output
                  </Typography.Text>
                  <pre
                    style={{
                      background: '#F5F7FA',
                      padding: 8,
                      borderRadius: 4,
                      fontSize: 12,
                      margin: '4px 0 0',
                      maxHeight: 200,
                      overflow: 'auto',
                    }}
                  >
                    {pretty(c.output)}
                  </pre>
                </div>
              )}
            </div>
          ),
        }))}
      />
    </div>
  );
};

export default ToolCallCard;
