import { Collapse } from 'antd';
import type { CollapseProps } from 'antd';
import React from 'react';

interface AdvancedSectionProps {
  /** 折叠区标题，默认「高级选项」 */
  title?: React.ReactNode;
  children: React.ReactNode;
  /** 默认是否展开，默认 false（收起） */
  defaultOpen?: boolean;
}

/**
 * 通用「高级选项」折叠容器。
 *
 * 所有创建/编辑表单复用：必填/常用字段在主区始终可见，
 * 可选高级字段包进 AdvancedSection 默认收起，降低入门负担。
 *
 * 基于 antd Collapse 单面板实现，标题前缀「▸」由 antd 展开箭头提供。
 */
const AdvancedSection: React.FC<AdvancedSectionProps> = ({
  title = '高级选项',
  children,
  defaultOpen = false,
}) => {
  const items: CollapseProps['items'] = [
    {
      key: 'advanced',
      label: title,
      children,
    },
  ];
  return (
    <Collapse
      items={items}
      defaultActiveKey={defaultOpen ? ['advanced'] : undefined}
      ghost
      style={{ marginTop: 8 }}
    />
  );
};

export default AdvancedSection;
