import type { SyncSchemeData } from '../../types.ts'

export interface DiffItemChange {
  category: 'scheme' | 'mr_binding' | 'execution_plan'
  field_name: string
  old_value: string
  new_value: string
}

export interface AddDiffItem {
  remote_scheme_id: string
  name: string
  repository_id: number
  repository_name: string
  branchs: string
  mr_trigger: boolean
  daily_build: boolean
  scheme_data: SyncSchemeData
}

export interface UpdateDiffItem {
  local_id: number
  remote_scheme_id: string
  name: string
  repository_name: string
  branchs: string
  changes: DiffItemChange[]
  new_scheme_data: SyncSchemeData
}

export interface DeleteDiffItem {
  local_id: number
  remote_scheme_id: string
  name: string
  repository_name: string
  branchs: string
  had_mr_trigger: boolean
  had_daily_build: boolean
}

export interface UnchangedDiffItem {
  local_id: number
  remote_scheme_id: string
  name: string
  repository_name: string
  branchs: string
}

export interface CalculateDiffResponse {
  pipeline_id: number
  pipeline_code: string
  pipeline_name: string
  summary: {
    add_count: number
    update_count: number
    delete_count: number
    unchanged_count: number
  }
  diff_details: {
    add_list: AddDiffItem[]
    update_list: UpdateDiffItem[]
    delete_list: DeleteDiffItem[]
    unchanged_list: UnchangedDiffItem[]
  }
}

export type DiffTabKey = 'update' | 'add' | 'delete' | 'unchanged'

export type DiffBadgeVariant = 'purple' | 'info' | 'primary'

export interface DiffCategoryBadgeMeta {
  label: string
  variant: DiffBadgeVariant
}

export interface DiffGroups {
  addList: AddDiffItem[]
  updateList: UpdateDiffItem[]
  deleteList: DeleteDiffItem[]
  unchangedList: UnchangedDiffItem[]
}

export interface DiffSummaryCounts {
  updateCount: number
  addCount: number
  deleteCount: number
  unchangedCount: number
  totalDiffCount: number
}

export interface SingleItemSyncParams {
  key: string
  direction: 'pull_to_local' | 'push_to_remote'
  category?: string
  action?: string
  local_id?: number
  remote_scheme_id?: string
  scheme_data?: SyncSchemeData
}

export function getDiffGroups(
  diffResult: CalculateDiffResponse | null | undefined,
): DiffGroups {
  const details = diffResult?.diff_details
  return {
    addList: details?.add_list || [],
    updateList: details?.update_list || [],
    deleteList: details?.delete_list || [],
    unchangedList: details?.unchanged_list || [],
  }
}

export function summarizeDiffCounts(
  diffResult: CalculateDiffResponse | null | undefined,
): DiffSummaryCounts {
  const { addList, updateList, deleteList, unchangedList } = getDiffGroups(diffResult)
  const summary = diffResult?.summary

  const updateCount = summary ? (summary.update_count || 0) : updateList.length
  const addCount = summary ? (summary.add_count || 0) : addList.length
  const deleteCount = summary ? (summary.delete_count || 0) : deleteList.length
  const unchangedCount = summary ? (summary.unchanged_count || 0) : unchangedList.length

  return {
    updateCount,
    addCount,
    deleteCount,
    unchangedCount,
    totalDiffCount: updateCount + addCount + deleteCount,
  }
}

export function getDefaultActiveTab(
  diffResult: CalculateDiffResponse | null | undefined,
): DiffTabKey {
  const { addList, updateList, deleteList } = getDiffGroups(diffResult)

  if (updateList.length > 0) {
    return 'update'
  }
  if (addList.length > 0) {
    return 'add'
  }
  if (deleteList.length > 0) {
    return 'delete'
  }
  return 'unchanged'
}

export function getDiffCategoryBadgeMeta(category: string): DiffCategoryBadgeMeta {
  switch (category) {
    case 'mr_binding':
      return { label: '🔀 MR 触发', variant: 'purple' }
    case 'execution_plan':
      return { label: '📅 执行计划', variant: 'info' }
    default:
      return { label: '⚙️ 执行方案', variant: 'primary' }
  }
}

export function formatDiffFieldValue(value: string | null | undefined): string {
  return value || '无'
}

export function buildUpdateFullSyncKey(
  localId: number,
  direction: 'pull_to_local' | 'push_to_remote',
): string {
  return `update-${localId}-full-${direction === 'pull_to_local' ? 'pull' : 'push'}`
}

export function buildUpdateFieldSyncKey(
  localId: number,
  category: string,
  direction: 'pull_to_local' | 'push_to_remote',
): string {
  return `update-${localId}-${category}-${direction === 'pull_to_local' ? 'pull' : 'push'}`
}

export function buildAddSyncKey(
  remoteSchemeId: string,
  action: 'pull' | 'delremote',
): string {
  return `add-${remoteSchemeId}-${action}`
}

export function buildDeleteSyncKey(
  localId: number,
  action: 'pushcreate' | 'dellocal',
): string {
  return `delete-${localId}-${action}`
}

export function isSyncBusy(syncingKey: string | null): boolean {
  return Boolean(syncingKey)
}

export function isItemSyncing(syncingKey: string | null, itemKey: string): boolean {
  return syncingKey === itemKey
}

export function buildDeletePushCreateSchemeData(item: DeleteDiffItem): SyncSchemeData {
  return {
    id: item.local_id,
    name: item.name,
    branch: item.branchs,
    mr_trigger: item.had_mr_trigger,
    daily_build: item.had_daily_build,
  }
}

export function resolveSyncApiBase(propApiBase: string | undefined, pathname: string): string {
  return propApiBase || (pathname.startsWith('/pipeline') ? '/pipeline/api' : '/api')
}
