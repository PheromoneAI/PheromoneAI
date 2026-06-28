import { Tag } from 'antd';
import React from 'react';

type Role = 'owner' | 'admin' | 'member' | 'write' | 'read';

/** 角色配色（三色：Owner 金 / Admin 蓝 / Member 灰；write/read 复用蓝/灰） */
const ROLE_COLOR: Record<Role, string> = {
  owner: 'gold',
  admin: 'blue',
  write: 'blue',
  member: 'default',
  read: 'default',
};

const ROLE_LABEL: Record<Role, string> = {
  owner: 'Owner',
  admin: 'Admin',
  write: 'Write',
  member: 'Member',
  read: 'Read',
};

interface RoleTagProps {
  role: Role;
  /** 自定义文案，缺省用 ROLE_LABEL */
  label?: string;
}

/**
 * 复用的角色标签（Owner / Admin / Member 三色）。
 *
 * Team 与 Agent 成员管理、列表「我的角色」列统一用此组件。
 */
const RoleTag: React.FC<RoleTagProps> = ({ role, label }) => {
  return <Tag color={ROLE_COLOR[role]}>{label ?? ROLE_LABEL[role]}</Tag>;
};

export default RoleTag;
