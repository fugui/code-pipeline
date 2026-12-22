import React, { useCallback, useEffect, useState } from 'react'
import {
  useConfirm,
  usePagination,
  useToast,
  type Department as CommonDepartment,
} from '@code/common'
import { Plus, RefreshCw } from 'lucide-react'
import { useSearchParams } from 'react-router-dom'
import { ManagedCommitter } from '../../types'
import {
  ApiError,
  createAuthFetch,
  createCommitter,
  deleteCommitter,
  getCommitterFilterOptions,
  getErrorMessage,
  listCommitters,
  syncCommitters,
  toggleCommitterStatus,
  updateCommitter,
} from '../../api'
import { usePipelineNavigate } from '../../utils/routing'
import { CommitterFilterBar } from './components/CommitterFilterBar'
import { CommitterTable } from './components/CommitterTable'
import { CommitterDetailDrawer } from './components/CommitterDetailDrawer'
import { CommitterCreateFormData, CommitterFormModal } from './components/CommitterFormModal'
import './ManagedCommitters.css'

export interface ManagedCommittersProps {
  isSuperAdmin?: boolean
  apiBase: string
  token: string
}

const INITIAL_CREATE_FORM: CommitterCreateFormData = {
  account: '',
  role: '',
  position_type: '',
  user_id: '',
}

export const ManagedCommittersPage: React.FC<ManagedCommittersProps> = ({
  isSuperAdmin = false,
  apiBase,
  token,
}) => {
  const { showToast } = useToast()
  const confirmDialog = useConfirm()
  const { navigateModule } = usePipelineNavigate()
  const [searchParams] = useSearchParams()
  const isLegacyGateLogsTab = searchParams.get('tab') === 'gate-logs'

  // 兼容旧链接 /managed-repos/committers?tab=gate-logs -> /mr/hook?tab=gate-logs
  useEffect(() => {
    if (isLegacyGateLogsTab) {
      navigateModule('/mr/hook?tab=gate-logs', { replace: true })
    }
  }, [isLegacyGateLogsTab, navigateModule])

  // ── Committer list state ──
  const [committers, setCommitters] = useState<ManagedCommitter[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [searchInput, setSearchInput] = useState('')
  const [searchQuery, setSearchQuery] = useState('')
  const [statusFilter, setStatusFilter] = useState('active')
  const [positionTypeFilter, setPositionTypeFilter] = useState('all')
  const [departmentFilter, setDepartmentFilter] = useState<number | null>(null)
  const [sortField, setSortField] = useState('appointed_at')
  const [sortOrder, setSortOrder] = useState<'asc' | 'desc'>('desc')
  const [filterOptions, setFilterOptions] = useState<{
    position_types: string[]
    departments: CommonDepartment[]
  }>({ position_types: [], departments: [] })
  const { page: currentPage, pageSize, setPage: setCurrentPage } = usePagination({
    defaultPageSize: 25,
  })

  // ── Drawer & form state ──
  const [detailCommitter, setDetailCommitter] = useState<ManagedCommitter | null>(null)
  const [editingCommitter, setEditingCommitter] = useState<ManagedCommitter | null>(null)
  const [createFormOpen, setCreateFormOpen] = useState(false)
  const [formData, setFormData] = useState<CommitterCreateFormData>(INITIAL_CREATE_FORM)
  const [syncing, setSyncing] = useState(false)

  // 搜索框 300ms 防抖
  useEffect(() => {
    const trimmed = searchInput.trim()
    if (trimmed === searchQuery) return
    const timer = window.setTimeout(() => {
      setSearchQuery(trimmed)
      setCurrentPage(1)
    }, 300)
    return () => window.clearTimeout(timer)
  }, [searchInput, searchQuery, setCurrentPage])

  const authFetch = useCallback(
    (url: string, options: RequestInit = {}) => createAuthFetch(token)(url, options),
    [token],
  )

  const fetchCommitters = useCallback(async () => {
    setLoading(true)
    try {
      const data = await listCommitters(
        {
          page: currentPage,
          page_size: pageSize,
          q: searchQuery || undefined,
          status: statusFilter,
          position_type: positionTypeFilter,
          department_id: departmentFilter,
          sort: sortField,
          order: sortOrder,
        },
        { apiBase, token },
      )
      setCommitters(data.items || [])
      setTotal(data.total || 0)
    } catch (err) {
      console.error('Failed to fetch committers:', err)
      showToast(getErrorMessage(err, '获取 Committer 列表失败'), 'error')
    } finally {
      setLoading(false)
    }
  }, [
    apiBase,
    token,
    currentPage,
    pageSize,
    searchQuery,
    statusFilter,
    positionTypeFilter,
    departmentFilter,
    sortField,
    sortOrder,
    showToast,
  ])

  const fetchFilterOptions = useCallback(async () => {
    try {
      const data = await getCommitterFilterOptions({ apiBase, token })
      setFilterOptions({
        position_types: data.position_types || [],
        departments: (data.departments || []) as CommonDepartment[],
      })
    } catch (err) {
      console.error('Failed to fetch filter options:', err)
    }
  }, [apiBase, token])

  useEffect(() => {
    if (isLegacyGateLogsTab) return
    fetchFilterOptions()
  }, [isLegacyGateLogsTab, fetchFilterOptions])

  useEffect(() => {
    if (isLegacyGateLogsTab) return
    fetchCommitters()
  }, [isLegacyGateLogsTab, fetchCommitters])

  const handleSort = (field: string) => {
    if (sortField === field) {
      setSortOrder((prev) => (prev === 'asc' ? 'desc' : 'asc'))
    } else {
      setSortField(field)
      setSortOrder('asc')
    }
    setCurrentPage(1)
  }

  const handleResetFilters = () => {
    setSearchInput('')
    setSearchQuery('')
    setStatusFilter('active')
    setPositionTypeFilter('all')
    setDepartmentFilter(null)
    setCurrentPage(1)
  }

  const handleSync = async () => {
    setSyncing(true)
    try {
      const result = await syncCommitters({ apiBase, token })
      let msg = `同步完成: 新增 ${result.new}, 更新 ${result.updated}, 免职 ${result.dismissed}, 自动建用户 ${result.auto_created_users}`
      if (result.dept_sync_enabled) {
        const failedPart = result.dept_failed ? `，失败 ${result.dept_failed}` : ''
        msg += `，部门同步 ${result.dept_synced ?? 0}（跳过 ${result.dept_skipped ?? 0}${failedPart}）`
      } else if ((result.dept_failed ?? 0) > 0) {
        msg += `，部门同步失败 ${result.dept_failed}`
      }
      showToast(msg, 'success')
      fetchCommitters()
      fetchFilterOptions()
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        showToast('SSO 会话已过期，请重新登录', 'error')
      } else if (err instanceof ApiError && err.status === 403) {
        showToast('仅超级管理员可执行同步操作', 'error')
      } else {
        showToast(`同步失败: ${getErrorMessage(err, '同步失败')}`, 'error')
      }
    } finally {
      setSyncing(false)
    }
  }

  const handleCreate = async () => {
    if (!formData.account.trim()) {
      showToast('账号 ID 不能为空', 'error')
      return
    }
    try {
      const body: Record<string, unknown> = {
        account: formData.account.trim(),
        role: formData.role,
        position_type: formData.position_type,
      }
      if (formData.user_id) body.user_id = formData.user_id

      await createCommitter(body, { apiBase, token })
      showToast('任命成功', 'success')
      setCreateFormOpen(false)
      setFormData(INITIAL_CREATE_FORM)
      fetchCommitters()
    } catch (err) {
      showToast(`任命失败: ${getErrorMessage(err, '任命失败')}`, 'error')
    }
  }

  const handleUpdate = async () => {
    if (!editingCommitter) return
    try {
      const body: Record<string, unknown> = {
        role: editingCommitter.role,
        position_type: editingCommitter.position_type,
        account: editingCommitter.account,
      }
      if (editingCommitter.user_id) body.user_id = editingCommitter.user_id

      await updateCommitter(editingCommitter.id, body, { apiBase, token })
      showToast('更新成功', 'success')
      setEditingCommitter(null)
      fetchCommitters()
    } catch (err) {
      showToast(`更新失败: ${getErrorMessage(err, '更新失败')}`, 'error')
    }
  }

  const handleToggleStatus = async (committer: ManagedCommitter) => {
    const action = committer.status === 'active' ? 'dismiss' : 'reactivate'
    const label = action === 'dismiss' ? '免职' : '复任'
    try {
      await toggleCommitterStatus(committer.id, action, { apiBase, token })
      showToast(`${label}成功`, 'success')
      fetchCommitters()
    } catch (err) {
      showToast(`${label}失败: ${getErrorMessage(err, `${label}失败`)}`, 'error')
    }
  }

  const handleDelete = async (committer: ManagedCommitter) => {
    const ok = await confirmDialog({
      title: '确认删除 Committer',
      content: `确认删除 Committer ${committer.account}？此操作不可恢复。`,
      type: 'danger',
      confirmText: '确认删除',
    })
    if (!ok) return
    try {
      await deleteCommitter(committer.id, { apiBase, token })
      showToast('删除成功', 'success')
      fetchCommitters()
    } catch (err) {
      showToast(`删除失败: ${getErrorMessage(err, '删除失败')}`, 'error')
    }
  }

  if (isLegacyGateLogsTab) {
    return null
  }

  const hasActiveFilters = Boolean(
    searchInput.trim() ||
      statusFilter !== 'active' ||
      positionTypeFilter !== 'all' ||
      departmentFilter !== null,
  )

  return (
    <div className="code-page code-committers-page">
      <div className="code-page-header code-committers-header">
        <div className="code-committers-header-main">
          <div className="code-committers-header-title-row">
            <h2 className="code-committers-title">Committer 人员台账</h2>
            <span className="code-committers-count-badge">共 {total} 人</span>
          </div>
          <p className="code-committers-subtitle">
            管理代码合入门禁授权的 Committer 名单、部门归属及任免变更记录。
          </p>
        </div>

        {isSuperAdmin && (
          <div className="code-committers-header-actions">
            <button
              type="button"
              className="btn btn-primary btn-small code-committers-action-btn"
              onClick={handleSync}
              disabled={syncing}
            >
              <RefreshCw size={14} className={syncing ? 'animate-spin' : ''} />
              {syncing ? '同步中...' : 'Star 同步'}
            </button>
            <button
              type="button"
              className="btn btn-secondary btn-small code-committers-action-btn"
              onClick={() => {
                setCreateFormOpen(true)
                setFormData(INITIAL_CREATE_FORM)
              }}
            >
              <Plus size={14} />
              手动任命
            </button>
          </div>
        )}
      </div>

      <div className="glass-card code-page-main-card code-committers-card">
        <CommitterFilterBar
          loading={loading}
          searchQuery={searchInput}
          statusFilter={statusFilter}
          positionTypeFilter={positionTypeFilter}
          departmentFilter={departmentFilter}
          positionTypes={filterOptions.position_types}
          departments={filterOptions.departments}
          hasActiveFilters={hasActiveFilters}
          onRefresh={fetchCommitters}
          onResetFilters={handleResetFilters}
          onSearchChange={setSearchInput}
          onStatusChange={(val) => {
            setStatusFilter(val)
            setCurrentPage(1)
          }}
          onPositionTypeChange={(val) => {
            setPositionTypeFilter(val)
            setCurrentPage(1)
          }}
          onDepartmentChange={(val) => {
            setDepartmentFilter(val)
            setCurrentPage(1)
          }}
        />

        <CommitterTable
          committers={committers}
          total={total}
          loading={loading}
          currentPage={currentPage}
          pageSize={pageSize}
          sortField={sortField}
          sortOrder={sortOrder}
          isSuperAdmin={isSuperAdmin}
          onSort={handleSort}
          onPageChange={setCurrentPage}
          onViewDetail={setDetailCommitter}
          onEdit={setEditingCommitter}
          onToggleStatus={handleToggleStatus}
          onDelete={handleDelete}
        />
      </div>

      <CommitterDetailDrawer
        committer={detailCommitter}
        onClose={() => setDetailCommitter(null)}
      />

      <CommitterFormModal
        apiBase={apiBase}
        authFetch={authFetch}
        editingCommitter={editingCommitter}
        onChangeEditing={setEditingCommitter}
        onCloseEdit={() => setEditingCommitter(null)}
        onSubmitEdit={handleUpdate}
        createFormOpen={createFormOpen}
        formData={formData}
        onChangeCreateForm={setFormData}
        onCloseCreate={() => setCreateFormOpen(false)}
        onSubmitCreate={handleCreate}
      />
    </div>
  )
}

export const ManagedCommitters = ManagedCommittersPage
