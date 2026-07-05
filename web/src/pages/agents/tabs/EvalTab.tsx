import { useEffect } from 'react';
import { history } from '@umijs/max';
import { Spin } from 'antd';

interface EvalTabProps {
  name: string;
  tid: string;
}

/**
 * Agent 详情「评估」Tab。
 *
 * add-web-eval-panel：把 add-web-agent-detail-tabs 的占位替换为 redirect。
 * 评估面板是一组独立页面（/agents/:name/eval/scenarios 等），不在 Tab 内嵌
 * 多级路由；进入 Tab 时直接 replace 到场景列表，URL 干净。
 *
 * 由 add-web-agent-detail-tabs 在 Agent 详情 ProTabs 中以 <EvalTab name={...} />
 * 挂载，故通过 prop 接收 agent name（兼容调用方）。
 */
export default function EvalTab({ name, tid }: EvalTabProps) {
  useEffect(() => {
    // replace 不留 /eval 这一层历史栈（spec scenario）
    history.replace(`/teams/${tid}/agents/${name}/eval/scenarios`);
  }, [name, tid]);

  return (
    <div style={{ textAlign: 'center', padding: 48 }}>
      <Spin />
    </div>
  );
}
