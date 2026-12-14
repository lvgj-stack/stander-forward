import type { SelectOption } from 'naive-ui'
import type { Role } from '@/api/types'

// 节点 / 隧道授权（spec 0022）共用：超级管理员本来就能使用全部资源，不作为授权选项

export const SUPER_ADMIN = 'SUPER_ADMIN'

export function grantRoleOptions(roles: Role[]): SelectOption[] {
  return roles
    .filter((r) => r.code !== SUPER_ADMIN)
    .map((r) => ({ label: r.name && r.name !== r.code ? `${r.name}（${r.code}）` : r.code, value: r.code }))
}

export function roleName(roles: Role[], code: string) {
  return roles.find((r) => r.code === code)?.name || code
}
