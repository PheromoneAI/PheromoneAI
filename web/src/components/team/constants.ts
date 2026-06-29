/** Team 相关前端常量（与后端 internal/team/types.go 对齐）。 */

/** Team name 最大长度（后端 NameMaxLen = 128） */
export const NAME_MAX_LEN = 128;

/** description 最大长度（前端约束，后端无强制上限） */
export const DESCRIPTION_MAX_LEN = 280;

/** Avatar URL 最大长度（后端 AvatarMaxLen = 512） */
export const AVATAR_MAX_LEN = 512;

/** 列表 description 截断长度 */
export const DESC_TRUNCATE = 60;

/** role → antd Tag color（spec: owner=蓝 / admin=绿 / member=灰） */
export const TEAM_ROLE_COLOR: Record<API.TeamRole, string> = {
  owner: 'blue',
  admin: 'green',
  member: 'default',
};

export const TEAM_ROLE_LABEL: Record<API.TeamRole, string> = {
  owner: 'Owner',
  admin: 'Admin',
  member: 'Member',
};
