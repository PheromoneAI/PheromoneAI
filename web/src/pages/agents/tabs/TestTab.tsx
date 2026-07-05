import { Alert, Card, Drawer, Typography } from 'antd';
import ChatWindow from '@/components/chat/ChatWindow';
import { t } from '@/locales/zh-CN';
import { useState } from 'react';

interface TestTabProps {
  name: string;
}

/**
 * 测试 Tab（沙盒聊天）。
 *
 * 顶部 Banner：沙盒不消耗配额、不写用户记忆。
 * 主体：ChatWindow（SSE 流式）。
 * 右侧抽屉：查看 eino state（v0.1 占位）。
 */
export default function TestTab({ name }: TestTabProps) {
  const [stateOpen, setStateOpen] = useState(false);
  return (
    <div>
      <Alert
        type="info"
        showIcon
        title={t.agentDetail.sandboxBanner}
        style={{ marginBottom: 16 }}
      />
      <Card
        size="small"
        styles={{ body: { padding: 12, height: '70vh', display: 'flex', flexDirection: 'column' } }}
        extra={
          <a onClick={() => setStateOpen(true)}>{t.agentDetail.viewState}</a>
        }
      >
        <ChatWindow agentName={name} />
      </Card>
      <Drawer
        title={t.agentDetail.viewState}
        open={stateOpen}
        onClose={() => setStateOpen(false)}
        size="large"
        styles={{ body: { width: 480 } }}
      >
        <Typography.Text type="secondary">{t.agentDetail.statePlaceholder}</Typography.Text>
      </Drawer>
    </div>
  );
}
