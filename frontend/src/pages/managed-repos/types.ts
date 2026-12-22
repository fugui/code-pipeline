import type { Department } from '@code/common'

export interface ManagedRepoMember {
  id: number
  name: string
  name_cn?: string
  username: string
  email?: string
  access_level: number
  role_names: string[]
  is_committer: boolean
  is_current_source_member: boolean
  inherit_from?: string
  inherit_from_path?: string
  join_way?: string
  expires_at?: string | null
  state?: string
  web_url?: string
}

export interface ManagedRepoMembersSummary {
  total: number
  direct: number
  inherited: number
  committer: number
}

export interface ManagedRepoMembersResponse {
  repo_id: number
  repo_name: string
  fetched_at: string
  summary: ManagedRepoMembersSummary
  items: ManagedRepoMember[]
}

export interface ManagedGroup {
  id: number
  name: string
  path: string
  full_path: string
  parent_id?: number
  synced_at?: string
  is_hidden?: boolean
}

export interface ManagedRepository {
  id: number
  managed_group_id: number
  group?: ManagedGroup
  name: string
  ssh_url: string
  http_url: string
  owner_id: number
  owner?: { id: number; name?: string; username?: string; email?: string }
  department_id?: number
  department?: Department
  subsystem_id?: number
  subsystem?: {
    id: number
    name: string
    identifier?: string
    parent_id?: number | null
    parent?: { id: number; name: string }
  }
  language?: string
  machine_type?: string
  tags?: string
  description?: string
  default_branch?: string
  is_active: boolean
  is_archived?: boolean
  is_hidden?: boolean
  related_members?: string[]
  bench_sync_status?: string
  bench_sync_error?: string
  bench_synced_at?: string
  webhook_registered: boolean
  branch_count?: number
  active_count?: number
  stale_unmerged_count?: number
  stale_merged_count?: number
  last_commit_time?: string
  created_at: string
}

export interface BranchMonitor {
  id: number
  managed_repository_id: number
  branch_name: string
  last_commit_hash: string
  last_commit_time: string
  last_author: string
  is_merged: boolean
  is_protected: boolean
  status: 'active' | 'merged_stale' | 'unmerged_stale'
}

export interface ArchElementOption {
  id: number
  identifier: string
  name_cn: string
  name_en: string
  type: 'product' | 'subsystem' | 'group' | 'module' | string
  parent_id: number | null
  repo_id: number | null
  fd_code?: string
  subdirectory?: string
}

export interface SystemUserOption {
  id: number
  name: string
  username: string
  email: string
  employee_id?: string
  department_id?: number
  department_name?: string
}

export interface SystemProductOption {
  id: number
  name: string
  identifier?: string
}

export interface SystemSubsystemOption {
  id: number
  name: string
  identifier?: string
  parent_id?: number | null
  product_name?: string
}

export interface CurrentUserInfo {
  id?: number
  name?: string
  email?: string
  employee_id?: string
}

export interface ManagedReposProps {
  isAdmin?: boolean
  isEmbedded?: boolean
  canManageArch?: boolean
  apiBase: string
  token: string
}

export type RepoSortField = 'name' | 'branch_count' | 'last_commit_time' | null
export type SortOrder = 'asc' | 'desc'

export const MACHINE_TYPE_OPTIONS: ReadonlyArray<{ code: string; label: string }> = [
  { code: 'SCH', label: '上位机' },
  { code: 'LCH', label: '下位机' },
  { code: 'DHH', label: '数据机' },
  { code: 'OTHER', label: '其它' },
]

export const MACHINE_TYPE_LABEL_MAP: Record<string, string> = {
  SCH: '上位机',
  LCH: '下位机',
  DHH: '数据机',
  OTHER: '其它',
}

export const EDIT_LANGUAGE_OPTIONS: ReadonlyArray<string> = [
  'C',
  'C++',
  'Python',
  'Java',
  'Shell/Bash',
  'Go',
  'Rust',
  'TypeScript',
  '其它',
]

export const CREATE_LANGUAGE_OPTIONS: ReadonlyArray<{ value: string; label: string }> = [
  { value: 'C', label: 'C' },
  { value: 'C++', label: 'C++' },
  { value: 'Python', label: 'Python' },
  { value: 'Java', label: 'Java' },
  { value: 'Shell/Bash', label: 'Shell / Bash' },
  { value: 'Go', label: 'Go' },
  { value: 'Rust', label: 'Rust' },
  { value: '其它', label: '其它 (Other)' },
]

interface TreeNode {
  group: ManagedGroup
  children: TreeNode[]
}

export const sortGroupsAsTree = (flatGroups: ManagedGroup[]): ManagedGroup[] => {
  const groupMap: Record<number, TreeNode> = {}
  flatGroups.forEach(g => {
    groupMap[g.id] = { group: g, children: [] }
  })

  const roots: TreeNode[] = []

  flatGroups.forEach(g => {
    const node = groupMap[g.id]
    if (g.parent_id && groupMap[g.parent_id]) {
      groupMap[g.parent_id].children.push(node)
    } else {
      roots.push(node)
    }
  })

  const sortNodes = (nodes: TreeNode[]) => {
    nodes.sort((a, b) => a.group.name.localeCompare(b.group.name))
    nodes.forEach(n => sortNodes(n.children))
  }
  sortNodes(roots)

  const result: ManagedGroup[] = []
  const dfs = (node: TreeNode) => {
    result.push(node.group)
    node.children.forEach(dfs)
  }
  roots.forEach(dfs)

  return result
}

export const isAnyAncestorHidden = (group: ManagedGroup, allGroups: ManagedGroup[]): boolean => {
  let current: ManagedGroup | undefined = group
  while (current && current.parent_id) {
    const parent: ManagedGroup | undefined = allGroups.find(g => g.id === current?.parent_id)
    if (parent && parent.is_hidden) {
      return true
    }
    current = parent
  }
  return false
}

export const getGroupAncestorIds = (
  group: ManagedGroup,
  allGroups: ManagedGroup[],
): number[] => {
  const byId = new Map<number, ManagedGroup>()
  allGroups.forEach(g => byId.set(g.id, g))

  const ancestorIds: number[] = []
  const visited = new Set<number>([group.id])
  let parentId = group.parent_id

  while (parentId && !visited.has(parentId)) {
    visited.add(parentId)
    const parent = byId.get(parentId)
    if (!parent) break
    ancestorIds.push(parent.id)
    parentId = parent.parent_id
  }

  return ancestorIds
}

export const mergeExpandedGroupIds = (
  prev: Record<number, boolean>,
  groupIds: number[],
): Record<number, boolean> => {
  let changed = false
  for (const id of groupIds) {
    if (!prev[id]) {
      changed = true
      break
    }
  }
  if (!changed) return prev

  const next: Record<number, boolean> = { ...prev }
  for (const id of groupIds) {
    next[id] = true
  }
  return next
}

export const formatLastCommitTime = (timeStr?: string): string => {
  if (!timeStr || timeStr.startsWith('0001-01-01')) return '-'
  try {
    const date = new Date(timeStr)
    if (date.getFullYear() <= 1970) return '-'
    return date.toLocaleString('zh-CN', { hour12: false }).replace(/:\d{2}$/, '')
  } catch {
    return '-'
  }
}

export const getCurrentUser = (
  token: string,
  systemUsers: SystemUserOption[],
): CurrentUserInfo | null => {
  try {
    const userStr = localStorage.getItem('user') || localStorage.getItem('userInfo')
    if (userStr) {
      const u = JSON.parse(userStr) as CurrentUserInfo
      if (u.id || u.email) return u
    }
  } catch {
    // ignore storage parse failure
  }

  if (token) {
    try {
      const payload = JSON.parse(atob(token.split('.')[1])) as {
        user_id?: number
        id?: number
        sub?: number | string
        name?: string
        username?: string
        email?: string
      }
      const uid = payload.user_id || payload.id || payload.sub
      if (uid) {
        const found = systemUsers.find(
          u => u.id === Number(uid) || (payload.email && u.email === payload.email),
        )
        if (found) return found
        return {
          id: Number(uid),
          name: payload.name || payload.username || '当前用户',
          email: payload.email,
        }
      }
    } catch {
      // ignore token parse failure
    }
  }
  return null
}
