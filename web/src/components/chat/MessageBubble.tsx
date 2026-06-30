import { Typography } from 'antd';
import type { FC } from 'react';
import type { ChatMessage } from '@/hooks/useAgentEvents';
import ToolCallCard from './ToolCallCard';

interface MessageBubbleProps {
  message: ChatMessage;
}

/**
 * 单条消息气泡。
 *
 * - user：蓝色右对齐
 * - assistant：灰白左对齐，支持 thinking 灰色斜体 + tool_call 嵌套
 * - system：淡黄居中
 */
const MessageBubble: FC<MessageBubbleProps> = ({ message }) => {
  if (message.role === 'system') {
    return (
      <div style={{ textAlign: 'center', margin: '12px 0' }}>
        <span
          style={{
            background: '#FDF6EC',
            color: '#909399',
            padding: '4px 12px',
            borderRadius: 6,
            fontSize: 12,
          }}
        >
          {message.content}
        </span>
      </div>
    );
  }

  const isUser = message.role === 'user';
  return (
    <div
      style={{
        display: 'flex',
        justifyContent: isUser ? 'flex-end' : 'flex-start',
        margin: '8px 0',
      }}
    >
      <div
        style={{
          maxWidth: '75%',
          padding: '8px 12px',
          borderRadius: 6,
          background: isUser ? '#1677FF' : '#F5F7FA',
          color: isUser ? '#FFFFFF' : '#303133',
          wordBreak: 'break-word',
        }}
      >
        {message.thinking && (
          <Typography.Paragraph
            style={{
              color: '#909399',
              fontStyle: 'italic',
              fontSize: 12,
              marginBottom: 4,
              whiteSpace: 'pre-wrap',
            }}
          >
            {message.thinking}
          </Typography.Paragraph>
        )}
        <div style={{ whiteSpace: 'pre-wrap' }}>{message.content}</div>
        {message.toolCalls && message.toolCalls.length > 0 && (
          <ToolCallCard calls={message.toolCalls} />
        )}
      </div>
    </div>
  );
};

export default MessageBubble;
