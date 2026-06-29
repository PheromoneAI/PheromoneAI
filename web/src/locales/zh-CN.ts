/**
 * 中文文案常量（v0.1 不引 i18n 库，集中常量便于 v0.2 翻译）。
 *
 * 规范（见 openspec/changes/add-web-auth-and-team-pages/design.md「文案规范」）：
 * - 不用 emoji
 * - 优先短句（"创建 Team" 不"创建一个新的 Team"）
 * - 错误信息明确（"模型 X 已被禁用" 不"出错了"）
 * - 数字带单位（"100 次/小时"）
 *
 * 用法：import { t } from '@/locales/zh-CN'; t.login.title
 */

export const t = {
  app: {
    name: 'agentmesh',
    subtitle: '团队 AI Agent 孵化平台',
  },
  login: {
    github: '使用 GitHub 登录',
    devHint: '生产环境请使用 GitHub 登录',
    devPlaceholder: '开发态：粘贴 JWT 或用户标识',
    success: '登录成功',
  },
  authCallback: {
    loading: '登录中…',
    failed: '登录失败，请重试',
  },
  onboarding: {
    title: '欢迎使用 agentmesh',
    subtitle: '开始前，先创建或加入一个 Team',
    createTitle: '创建你的第一个 Team',
    createDesc: 'Team 是组织 Agent、成员和模型的单元。',
    createBtn: '创建 Team',
    inviteTitle: '等待邀请',
    inviteDesc: '联系你的同事或管理员把你加入 Team。',
    refreshBtn: '已加入，刷新',
  },
  team: {
    create: '创建 Team',
    createSuccess: 'Team 创建成功',
    delete: '删除 Team',
    deleteConfirm: '删除后将无法恢复，且其下 Agent 需先迁移。确认删除？',
    deleteSuccess: 'Team 已删除',
    settings: '设置',
    members: '成员管理',
    models: '模型管理',
    agents: 'Agent',
    memberUnit: '成员',
    agentUnit: 'Agents',
    emptyAgents: '该 Team 暂无 Agent',
    createAgent: '创建 Agent',
    name: '名称',
    nameTooltip: 'Team 的显示名称，可后续修改',
    description: '描述',
    avatar: '头像 URL',
    descriptionPlaceholder: '一句话介绍这个 Team',
    role: '我的角色',
  },
  member: {
    add: '添加成员',
    addSuccess: '成员已添加',
    remove: '移除',
    removeConfirm: '确认移除该成员？',
    removeSuccess: '成员已移除',
    role: '角色',
    userId: '用户 ID',
    userIdPlaceholder: 'u_xxxx',
    userIdTooltip: 'user_id 形如 u_xxxx，从用户登录信息获取',
    joinedAt: '加入时间',
    displayName: '成员',
    lastOwnerError: '无法降级，请先指派新 Owner',
    memberExistsError: '该用户已是 Team 成员',
  },
  model: {
    add: '添加模型',
    addSuccess: '模型添加成功',
    updateSuccess: '模型已更新',
    delete: '删除',
    deleteConfirm: '确认删除该模型？',
    deleteSuccess: '模型已删除',
    name: '名称',
    provider: 'Provider',
    modelName: '模型名',
    apiBaseURL: 'API Base URL',
    apiKey: 'API Key',
    apiKeyReset: '重置 API Key',
    apiKeyTooltip: 'API Key 加密存储，仅创建时输入一次',
    apiKeyPlaceholder: 'sk-...',
    rateLimitPerMin: '每分钟调用上限',
    rateLimitPerMinTooltip: '可选，每分钟最多调用次数',
    maxTokensPerDay: '每日 Token 上限',
    defaultMaxTokens: '默认最大 Tokens',
    defaultTemperature: '默认 Temperature',
    defaultTopP: '默认 Top P',
    enabled: '启用',
    status: '状态',
    apiKeyPreview: 'API Key',
    inUseError: '模型已被 Agent 引用，请先迁移',
  },
  admin: {
    teams: '全部 Team',
    search: '搜索 Team 名称',
    includeDeleted: '含已删除',
    appointOwner: '指派 Owner',
    appointOwnerSuccess: 'Owner 已指派',
    appointOwnerPlaceholder: '输入 user_id（u_xxxx）',
    teamID: 'Team ID',
    createdAt: '创建时间',
  },
  status: {
    draft: '草稿',
    published: '已发布',
    disabled: '已禁用',
    archived: '已归档',
  },
  visibility: {
    private: '私有',
    public: '公开',
  },
  common: {
    edit: '编辑',
    save: '保存',
    cancel: '取消',
    confirm: '确认',
    back: '返回',
    refresh: '刷新',
    loading: '加载中…',
    empty: '暂无数据',
    operations: '操作',
    serverBusy: '服务器繁忙，请稍后重试',
    networkError: '网络异常，请检查连接',
    loginExpired: '登录已过期',
    operationFailed: '操作失败',
    todayCalls: '今日调用 {count} 次',
  },
} as const;

export type Locale = typeof t;
export default t;
