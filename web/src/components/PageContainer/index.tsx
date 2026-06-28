import { PageContainer as ProPageContainer } from '@ant-design/pro-components';
import type { PageContainerProps } from '@ant-design/pro-components';
import React from 'react';

/**
 * 薄封装 ProPageContainer，统一页面标题样式。
 *
 * 所有业务页面强制用此组件作为顶层容器（见 openspec/project.md「页面布局统一」）：
 * - 列表页：PageContainer + ProTable
 * - 详情页：PageContainer + Tabs
 * - 表单：ModalForm / DrawerForm
 */
const PageContainer: React.FC<PageContainerProps> = (props) => {
  return (
    <ProPageContainer
      header={{
        // 统一标题样式：不显示幽灵面包屑的额外 padding
        ghost: false,
      }}
      childrenContentStyle={{
        paddingInline: 24,
        paddingBlock: 24,
      }}
      {...props}
    />
  );
};

export default PageContainer;
