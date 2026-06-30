import { Drawer, Tabs, Typography, Tag, Button, Space } from 'antd';
import { CopyOutlined } from '@ant-design/icons';
import ReactMarkdown from 'react-markdown';
import { useRunDetail } from '@/services/api/runs';
import { t } from '@/locales/zh-CN';

interface RunDetailDrawerProps {
  agentName: string;
  runID: string | null;
  open: boolean;
  onClose: () => void;
  /** 「复制到沙盒」回调（把 input 传给 TestTab） */
  onCopyToSandbox?: (input: unknown) => void;
}

const STATUS_COLOR: Record<string, string> = {
  success: 'green',
  failed: 'red',
  cancelled: 'default',
  timeout: 'orange',
  interrupted: 'blue',
  pending: 'default',
  running: 'processing',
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
 * run 详情抽屉（LogsTab 点击行展开）。
 *
 * 三 Tab：事件流 / 最终输出 / Metadata。
 * - 事件流按 seq 渲染，thinking / tool_call 默认折叠（Collapse）
 * - 最终输出 Markdown 渲染
 * - Metadata JSON 树状
 * - 底部「复制到沙盒」按钮把 input 传给 TestTab
 */
export default function RunDetailDrawer({
  agentName,
  runID,
  open,
  onClose,
  onCopyToSandbox,
}: RunDetailDrawerProps) {
  const { data: run, isLoading } = useRunDetail(open ? agentName : undefined, runID ?? undefined);

  const events = run?.events ?? [];
  const input = run?.input;

  return (
    <Drawer
      open={open}
      onClose={onClose}
      width={640}
      title={
        <Space>
          <span>Run 详情</span>
          {run && (
            <Tag color={STATUS_COLOR[run.status] ?? 'default'}>{run.status}</Tag>
          )}
        </Space>
      }
      footer={
        onCopyToSandbox && (
          <div style={{ textAlign: 'right' }}>
            <Button
              icon={<CopyOutlined />}
              onClick={() => input && onCopyToSandbox(input)}
              disabled={!input}
            >
              复制到沙盒
            </Button>
          </div>
        )
      }
    >
      {isLoading ? (
        <Typography.Text type="secondary">{t.common.loading}</Typography.Text>
      ) : !run ? (
        <Typography.Text type="secondary">{t.common.empty}</Typography.Text>
      ) : (
        <>
          <Space size="large" style={{ marginBottom: 16 }}>
            <Typography.Text>run_id: {run.run_id}</Typography.Text>
            <Typography.Text>耗时: {run.duration_ms}ms</Typography.Text>
            <Typography.Text>Tokens: {run.total_tokens}</Typography.Text>
          </Space>
          <Tabs
            items={[
              {
                key: 'events',
                label: '事件流',
                children: (
                  <div style={{ maxHeight: 480, overflow: 'auto' }}>
                    {events.length === 0 ? (
                      <Typography.Text type="secondary">{t.common.empty}</Typography.Text>
                    ) : (
                      events.map((ev) => (
                        <div
                          key={ev.event_id}
                          style={{
                            padding: '6px 0',
                            borderBottom: '1px solid #F0F0F0',
                          }}
                        >
                          <Tag>{ev.event_type}</Tag>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            #{ev.seq}
                          </Typography.Text>
                          <pre
                            style={{
                              fontSize: 12,
                              margin: '4px 0 0',
                              whiteSpace: 'pre-wrap',
                              wordBreak: 'break-word',
                            }}
                          >
                            {pretty(ev.data)}
                          </pre>
                        </div>
                      ))
                    )}
                  </div>
                ),
              },
              {
                key: 'output',
                label: '最终输出',
                children: (
                  <div>
                    {typeof run.output === 'string' ? (
                      <ReactMarkdown>{run.output}</ReactMarkdown>
                    ) : (
                      <pre style={{ fontSize: 12, whiteSpace: 'pre-wrap' }}>
                        {pretty(run.output)}
                      </pre>
                    )}
                  </div>
                ),
              },
              {
                key: 'metadata',
                label: 'Metadata',
                children: (
                  <pre
                    style={{
                      background: '#F5F7FA',
                      padding: 12,
                      borderRadius: 6,
                      fontSize: 12,
                      whiteSpace: 'pre-wrap',
                      wordBreak: 'break-word',
                    }}
                  >
                    {pretty(run.metadata)}
                  </pre>
                ),
              },
            ]}
          />
        </>
      )}
    </Drawer>
  );
}
