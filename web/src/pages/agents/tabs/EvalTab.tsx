import { Button, Empty, Card } from 'antd';
import { history } from '@umijs/max';
import { t } from '@/locales/zh-CN';

interface EvalTabProps {
  name: string;
}

/**
 * 评估 Tab 占位壳。
 *
 * 真实评估 UI 由 add-web-eval-panel 接管（替换此 Empty）。
 * 「打开评估面板」按钮跳 /agents/:name/eval/scenarios（9.3 落地后生效）。
 */
export default function EvalTab({ name }: EvalTabProps) {
  return (
    <Card>
      <Empty description={t.agentDetail.evalPlaceholder}>
        <Button type="primary" onClick={() => history.push(`/agents/${name}/eval/scenarios`)}>
          {t.agentDetail.openEvalPanel}
        </Button>
      </Empty>
    </Card>
  );
}
