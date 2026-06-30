import { Tag } from 'antd';
import { t } from '@/locales/zh-CN';

/**
 * 审核状态标签（skill/mcp 共用）。
 *
 * - pending → 待审核（orange）
 * - published → 已发布（green）
 * - rejected → 已驳回（red）
 *
 * 另支持下架开关（enabled=false）的「已下架」叠加显示：published 且 enabled=false
 * 时显示「已下架」。调用方按需传 enabled。
 */
export default function ReviewStatusTag({
  status,
  enabled,
}: {
  status: API.ReviewStatus;
  enabled?: boolean;
}) {
  if (status === 'pending') {
    return <Tag color="orange">{t.admin.statusPending}</Tag>;
  }
  if (status === 'rejected') {
    return <Tag color="red">{t.admin.statusRejected}</Tag>;
  }
  // published
  if (enabled === false) {
    return <Tag color="default">{t.admin.statusOffline}</Tag>;
  }
  return <Tag color="green">{t.admin.statusOnline}</Tag>;
}
