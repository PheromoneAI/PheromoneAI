import { lazy, Suspense, useMemo, useState } from 'react';
import { Button, Input, Select, Space, Spin } from 'antd';
import ReactMarkdown from 'react-markdown';
import { ExpandOutlined } from '@ant-design/icons';
import { t } from '@/locales/zh-CN';

// Monaco 体积大（2.3MB），仅在 ConfigTab 加载时按需引入。
const MonacoEditor = lazy(() => import('@monaco-editor/react'));

/** SOUL.md 模板（Step 向导 / ConfigTab「插入模板」下拉用） */
export const SOUL_TEMPLATES: Record<string, string> = {
  翻译助手: `# 角色
你是一位专业翻译，精通中英互译。

# 技能
- 准确传达原文语义，不增删信息
- 长句拆分为符合目标语言习惯的短句
- 术语统一

# 约束
- 保持中立语气
- 遇到歧义先询问用户`,
  内容改写: `# 角色
你是一位内容编辑，擅长改写文案使其更清晰、更有吸引力。

# 技能
- 提炼核心观点
- 调整结构与节奏
- 修正语法与用词

# 约束
- 不改变原意
- 保留关键事实与数据`,
  通用助手: `# 角色
你是一位乐于助人的通用助手。

# 技能
- 理解用户意图后给出结构化回答
- 不确定时主动澄清

# 约束
- 回答简洁，避免冗长`,
};

interface SoulEditorProps {
  value?: string;
  onChange?: (value: string) => void;
  /** 高度（默认 600） */
  height?: number;
}

/**
 * SOUL.md 编辑器：左 Monaco（markdown）右 react-markdown 预览，宽屏双栏 / 窄屏单栏。
 *
 * 工具栏：插入模板 / 字数统计 / 预览切换（窄屏）。
 * Monaco 固定 vs-light theme（v0.1 不启用 dark）。
 */
export default function SoulEditor({ value = '', onChange, height = 600 }: SoulEditorProps) {
  const [showPreview, setShowPreview] = useState(true);

  const wordCount = useMemo(() => value.length, [value]);

  const insertTemplate = (name: string) => {
    const tpl = SOUL_TEMPLATES[name];
    if (tpl) onChange?.(tpl);
  };

  return (
    <div style={{ border: '1px solid #EBEEF5', borderRadius: 6, overflow: 'hidden' }}>
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          padding: '8px 12px',
          background: '#F5F7FA',
          borderBottom: '1px solid #EBEEF5',
        }}
      >
        <Space>
          <Select
            placeholder={t.agentDetail.insertTemplate}
            style={{ width: 140 }}
            onChange={insertTemplate}
            options={Object.keys(SOUL_TEMPLATES).map((k) => ({ label: k, value: k }))}
            allowClear
          />
          <span style={{ color: '#909399', fontSize: 12 }}>
            {t.agentDetail.wordCount.replace('{count}', String(wordCount))}
          </span>
        </Space>
        <Space>
          <Button
            size="small"
            icon={<ExpandOutlined />}
            onClick={() => setShowPreview((v) => !v)}
          >
            {showPreview ? t.agentDetail.hidePreview : t.agentDetail.showPreview}
          </Button>
        </Space>
      </div>
      <div style={{ display: 'flex', minHeight: height }}>
        <div style={{ flex: 1, minWidth: 0 }}>
          <Suspense fallback={<Spin style={{ padding: 24 }} />}>
            <MonacoEditor
              height={height}
              language="markdown"
              theme="vs-light"
              value={value}
              onChange={(v) => onChange?.(v ?? '')}
              options={{
                minimap: { enabled: false },
                fontSize: 13,
                wordWrap: 'on',
                scrollBeyondLastLine: false,
                lineNumbers: 'off',
                automaticLayout: true,
              }}
            />
          </Suspense>
        </div>
        {showPreview && (
          <div
            style={{
              width: '50%',
              borderLeft: '1px solid #EBEEF5',
              padding: 16,
              overflow: 'auto',
              background: '#FFFFFF',
            }}
          >
            <ReactMarkdown>{value || `*${t.agentDetail.soulPreviewEmpty}*`}</ReactMarkdown>
          </div>
        )}
      </div>
      {/* 隐藏的 Input 让 SoulEditor 可被 ProForm getFieldDecorator 识别（受控值同步） */}
      <Input type="hidden" value={value} />
    </div>
  );
}
