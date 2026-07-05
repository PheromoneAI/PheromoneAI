import { Modal, Checkbox, Typography, Alert } from 'antd';
import { useEffect, useState } from 'react';

interface OneTimeSecretModalProps {
  open: boolean;
  /** 一次性展示的明文（SK / Bearer token） */
  secret: string;
  title: string;
  warning?: string;
  onClose: () => void;
}

/**
 * 一次性密钥展示 Modal。
 *
 * - 大字号粗体显示明文，便于选中复制
 * - 「我已复制」复选框未勾选时「关闭」按钮 disabled
 * - 关闭后再无法查看（spec: Token/SK 一次性展示）
 */
export default function OneTimeSecretModal({
  open,
  secret,
  title,
  warning,
  onClose,
}: OneTimeSecretModalProps) {
  const [confirmed, setConfirmed] = useState(false);

  useEffect(() => {
    if (open) setConfirmed(false);
  }, [open]);

  return (
    <Modal
      open={open}
      title={title}
      onCancel={onClose}
      okText="关闭"
      okButtonProps={{ disabled: !confirmed }}
      onOk={onClose}
      cancelButtonProps={{ style: { display: 'none' } }}
      mask={{ closable: false }}
      closable={false}
    >
      <Alert
        type="warning"
        title={warning ?? '请立即复制保存，关闭后将无法再次查看'}
        style={{ marginBottom: 16 }}
      />
      <div
        style={{
          background: '#F5F7FA',
          padding: 16,
          borderRadius: 6,
          wordBreak: 'break-all',
          marginBottom: 16,
        }}
      >
        <Typography.Text
          strong
          copyable
          style={{ fontSize: 16, fontFamily: 'monospace' }}
        >
          {secret}
        </Typography.Text>
      </div>
      <Checkbox checked={confirmed} onChange={(e) => setConfirmed(e.target.checked)}>
        我已复制保存
      </Checkbox>
    </Modal>
  );
}
