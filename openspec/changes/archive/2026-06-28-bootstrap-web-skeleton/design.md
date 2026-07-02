# Design Decisions

## 为什么选 Ant Design Pro V6 + Umi

pheromoneai 是企业级管理后台（不是 ToC 产品），关键诉求是**功能开箱即用 + 设计统一专业 + 符合国内用户审美**。Pro V6 + Umi 是国内中后台的事实标准方案：

| 维度 | 自拼装 (Vite+React+AntD) | **Ant Design Pro V6 + Umi** | Refine | React Admin |
|------|:------------------------:|:----------------------------:|:------:|:-----------:|
| Layout / 菜单 / 面包屑 | 自己写 | ⭐ 内置 ProLayout | 内置 | 内置 |
| 国际化 | 自己集成 | ⭐ 内置 | 内置 | 内置 |
| 权限路由 | 自己写 | ⭐ 内置 access | 内置 | 内置 |
| Mock 数据 | 自己接 | ⭐ 内置 | 内置 | ❌ |
| 业务组件（Pro 系列） | ❌ | ⭐ ProTable/Form/Descriptions | ❌ | 自带但 UI 不主流 |
| 设计语言 | 需自定义 | ⭐ AntD 设计规范完整 | ❌ 中性 | 中性 |
| 国内招聘 / 文档 | - | ⭐ 主流 | 较少 | 较少 |
| 维护方 | 自己 | ⭐ 蚂蚁集团 | 个人 | 个人 |

**核心收益**：业务页面用 ProTable + ProForm，**列表 + 详情 + 编辑 90% 代码不用写**，专注业务逻辑。

## AntD Pro V6 是什么

蚂蚁集团 2026 发布的 V6：
- 技术栈：React 19 + antd v6 + utoo（新构建工具，比 Vite 快 42%）
- AI 助手开箱即用（参考 antd.com 官网说明）
- 整套设计规范：「确定性 / 意义感 / 生长性 / 自然」
- ProLayout / ProTable / ProForm / ProDescriptions / ProCard 五大业务组件

## Umi 4 vs Vite 直接配置

Umi 4 是蚂蚁前端框架：
- 内部用 utoo / webpack 5 / Vite 双引擎
- 一份 `.umirc.ts` 配齐：构建 / 路由 / 数据流 / Mock / 国际化 / 权限
- 与 Pro V6 深度集成，开箱即用

**比起 Vite 直接配**：少写 200+ 行配置代码，路由 / 权限 / Mock 一键接入。

## 不选 Refine / React Admin

- **Refine**：headless，灵活但需自己拼 UI，国内中文资料少
- **React Admin**：UI 老旧（Material-UI 风格），不符合国内审美

## 设计原则（视觉与交互）

按用户要求"简洁大方、少 AI 味、符合中国用户审美、清晰、统一"：

### 配色

```
主色 Primary:     #1677FF    (AntD 默认蓝，中国互联网产品主流色)
成功 Success:     #22C55E
警告 Warning:     #F59E0B
错误 Error:       #EF4444
信息 Info:        #909399
背景 Background:  #F5F7FA    (浅灰偏冷，比纯白柔和)
卡片 Card:        #FFFFFF + 1px border #EBEEF5
文字 主要:        #1F2937
文字 辅助:        #6B7280
文字 弱化:        #9CA3AF
```

**避坑**：
- 不用紫色 / 渐变（OpenAI / Anthropic 风格，AI 味重）
- 不用全黑 dark mode 默认（国内用户偏好浅色界面）
- 不用过度圆角（borderRadius=6 即可，不用 12+ 的"卡通感"）

### 字体

```
font-family:
  -apple-system, BlinkMacSystemFont,
  "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei",
  "Helvetica Neue", Helvetica, Arial, sans-serif;
```

优先系统中文字体，不引入 Inter（英文优化但中文渲染差）。

### 布局原则

- **页面统一用 ProPageContainer**：标题 / 面包屑 / 操作区 / 内容区 4 段式
- **列表页统一用 ProTable**：搜索表单 + Table + 工具栏（刷新 / 设置列）
- **表单统一用 ProForm**：ModalForm / DrawerForm 区分简单 vs 复杂表单
- **详情页用 ProDescriptions** 展示 K-V

### 信息密度

中国用户偏好**信息密度高**的界面（参考飞书、钉钉、阿里云后台）：
- ProTable 默认 size="middle"（不要 large）
- 行高紧凑
- 关键属性靠 ProDescriptions 紧凑展示

### 默认值与说明

- 所有表单字段尽量有合理 default（用户不填也能用）
- **关键属性必须有 tooltip / extra 说明**（如：可见性、配额、模型选择）
- 减少必填项，能后置 publish 时校验的不在 draft 创建时校验

## 状态管理：TanStack Query + Umi model

- 服务端态：**TanStack Query** v5（成熟，全球主流）
- 局部 UI 态：**Umi model**（`@umijs/max` 自带，轻量）
- **不引入 redux / mobx**

理由：Umi 自带的 dva/model 在 v4 退化为轻量 model，跟 Zustand 类似但与 Umi 集成。

## SSE 仍要自实现

AntD Pro 无 SSE 方案，自实现 `useSSE` Hook（与之前 spec 一致）。

JWT 传递走 query string（如 `/api/runs/.../events?token=xxx`），EventSource 不支持自定义 Header。Gateway 在 SSE 端点上允许这种方式。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| react-i18next | AntD Pro 自带国际化方案，v0.1 单语种暂不启用 |
| Storybook | ProComponents 自带在线 demo |
| Tailwind | AntD Token + Pro 已够 |
| Sentry | 运维 proposal 接入 |
| recharts / echarts | 评估面板 proposal 引入 |
| monaco-editor | SOUL 编辑器 proposal 引入 |
