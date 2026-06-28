import { Result, Button } from 'antd';
import { history } from '@umijs/max';

export default function NoAuthPage() {
  return (
    <Result
      status="403"
      title="403"
      subTitle="抱歉，你没有权限访问该页面。"
      extra={
        <Button type="primary" onClick={() => history.push('/')}>
          返回首页
        </Button>
      }
    />
  );
}
