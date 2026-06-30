import { useEffect } from 'react';
import { history, useParams } from '@umijs/max';
import { Spin } from 'antd';

/**
 * Agent 详情「评估」Tab。
 *
 * add-web-eval-panel：把 add-web-agent-detail-tabs 的占位替换为 redirect。
 * 评估面板是一组独立页面（/agents/:name/eval/scenarios 等），不在 Tab 内嵌
 * 多级路由；进入 Tab 时直接 replace 到场景列表，URL 干净。
 *
 * 注：本组件由 add-web-agent-detail-tabs 在 Agent 详情 ProTabs 中挂载。
 * 9.2 未合并时本文件独立存在，9.2 合并后覆盖其占位实现。
 */
const EvalTab: React.FC = () => {
  const { name } = useParams<{ name: string }>();

  useEffect(() => {
    // replace 不留 /eval 这一层历史栈（spec scenario）
    history.replace(`/agents/${name}/eval/scenarios`);
  }, [name]);

  return (
    <div style={{ textAlign: 'center', padding: 48 }}>
      <Spin />
    </div>
  );
};

export default EvalTab;
