import { PageContainer } from '@ant-design/pro-components';
import { Result } from 'antd';

/**
 * Team 列表页（占位）。
 *
 * 真实实现由后续 add-web-auth-and-team-pages proposal 接入。
 * 此处仅提供骨架占位，验证 ProLayout + ProPageContainer 布局链路。
 */
export default function Teams() {
  return (
    <PageContainer
      header={{
        title: '团队',
        breadcrumb: {},
      }}
    >
      <Result
        status="info"
        title="团队列表"
        subTitle="此页面由 add-web-auth-and-team-pages proposal 实现"
      />
    </PageContainer>
  );
}
