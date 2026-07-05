import { useEffect, useRef, useState } from 'react';
import { Button, Input, Space, Spin, Statistic, Typography, Alert } from 'antd';
import { SendOutlined, ReloadOutlined, StopOutlined } from '@ant-design/icons';
import { useAgentEvents } from '@/hooks/useAgentEvents';
import MessageBubble from './MessageBubble';
import { t } from '@/locales/zh-CN';

interface ChatWindowProps {
  agentName: string;
}

/**
 * 沙盒聊天主体（TestTab 用）。
 *
 * - 消息列表（自动滚到底）
 * - 输入框：Enter 发送 / Shift+Enter 换行
 * - 顶部统计：当前 thread Token 消耗
 * - receiving 时显示「停止」按钮（调 cancel 端点）
 * - 「重置」按钮换新 thread_id
 */
export default function ChatWindow({ agentName }: ChatWindowProps) {
  const {
    messages,
    phase,
    totalTokens,
    error,
    sendMessage,
    cancel,
    reset,
  } = useAgentEvents(agentName);
  const [input, setInput] = useState('');

  const listRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (listRef.current) {
      listRef.current.scrollTop = listRef.current.scrollHeight;
    }
  }, [messages]);

  const busy = phase === 'sending' || phase === 'receiving';

  const submit = () => {
    const text = input.trim();
    if (!text || busy) return;
    sendMessage(text);
    setInput('');
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      <Space size="large" style={{ padding: '8px 0', borderBottom: '1px solid #EBEEF5' }}>
        <Statistic
          title={t.agentDetail.tokenUsage}
          value={totalTokens}
          styles={{ content: { fontSize: 16 } }}
        />
        <Statistic
          title={t.agentDetail.chatStatus}
          value={
            phase === 'idle'
              ? t.agentDetail.statusIdle
              : phase === 'sending'
                ? t.agentDetail.statusSending
                : phase === 'receiving'
                  ? t.agentDetail.statusReceiving
                  : phase === 'error'
                    ? t.agentDetail.statusError
                    : t.agentDetail.statusCompleted
          }
          styles={{ content: { fontSize: 14 } }}
        />
      </Space>

      {error && (
        <Alert
          type="error"
          title={error}
          style={{ margin: '8px 0' }}
          closable
        />
      )}

      <div
        ref={listRef}
        style={{ flex: 1, overflow: 'auto', padding: '8px 0', minHeight: 280 }}
      >
        {messages.length === 0 ? (
          <div style={{ textAlign: 'center', color: '#909399', padding: 40 }}>
            <Typography.Text type="secondary">
              {t.agentDetail.chatEmpty}
            </Typography.Text>
          </div>
        ) : (
          messages.map((m, i) => <MessageBubble key={i} message={m} />)
        )}
        {phase === 'sending' && (
          <div style={{ textAlign: 'center', padding: 8 }}>
            <Spin size="small" />
          </div>
        )}
      </div>

      <div style={{ borderTop: '1px solid #EBEEF5', paddingTop: 8 }}>
        <Input.TextArea
          autoSize={{ minRows: 1, maxRows: 4 }}
          value={input}
          onChange={(e) => setInput(e.target.value)}
          placeholder={t.agentDetail.inputPlaceholder}
          disabled={busy}
          onPressEnter={(e) => {
            if (!e.shiftKey) {
              e.preventDefault();
              submit();
            }
          }}
        />
        <Space style={{ marginTop: 8, width: '100%', justifyContent: 'space-between' }}>
          <Button icon={<ReloadOutlined />} onClick={reset} disabled={busy}>
            {t.agentDetail.reset}
          </Button>
          {busy ? (
            <Button danger icon={<StopOutlined />} onClick={cancel}>
              {t.agentDetail.stop}
            </Button>
          ) : (
            <Button
              type="primary"
              icon={<SendOutlined />}
              onClick={submit}
              disabled={!input.trim()}
            >
              {t.agentDetail.send}
            </Button>
          )}
        </Space>
      </div>
    </div>
  );
}
