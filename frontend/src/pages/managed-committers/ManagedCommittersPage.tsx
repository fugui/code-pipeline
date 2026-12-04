import React, { useCallback, useEffect, useState } from 'react'
import {
  useConfirm,
  usePagination,
  useToast,
  type Department as CommonDepartment,
} from '@code/common'
import { History, Users } from 'lucide-react'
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
import { CommitterFilterBar } from './components/CommitterFilterBar'
import { CommitterTable } from './components/CommitterTable'
import { CommitterDetailDrawer } from './components/CommitterDetailDrawer'
import { CommitterCreateFormData, CommitterFormModal } from './components/CommitterFormModal'
import { MergeGateLogsTab } from './components/MergeGateLogsTab'
import './ManagedCommitters.css'

export interface ManagedCommittersProps {
  isSuperAdmin?: boolean
  apiBase: string
  token: string
}

type TabType = 'committers' | 'gate-logs'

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
  const [searchParams, setSearchParams] = useSearchParams()
  const [activeTab, setActiveTab] = useState<TabType>(() => {
    const tab = searchParams.get('tab')
    return tab === 'gate-logs' ? 'gate-logs' : 'committers'
  })

  useEffect(() => {
    const tab = searchParams.get('tab')
    const newTab: TabType = tab === 'gate-logs' ? 'gate-logs' : 'committers'
    if (newTab !== activeTab) {
      setActiveTab(newTab)
    }
  }, [searchParams, activeTab])

  const handleTabChange = (tab: TabType) => {
    setActiveTab(tab)
    const newParams = new URLSearchParams(searchParams)
    if (tab === 'committers') {
      newParams.delete('tab')
    } else {
      newParams.set('tab', tab)
    }
    setSearchParams(newParams)
  }

  // ── Committer list state ──
  const [committers, setCommitters] = useState<ManagedCommitter[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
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
    fetchFilterOptions()
  }, [fetchFilterOptions])

  useEffect(() => {
    if (activeTab === 'committers') {
      fetchCommitters()
    }
  }, [fetchCommitters, activeTab])

  const handleSort = (field: string) => {
    if (sortField === field) {
      setSortOrder((prev) => (prev === 'asc' ? 'desc' : 'asc'))
    } else {
      setSortField(field)
      setSortOrder('asc')
    }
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

  return (
    <div className="code-page code-committers-page">
      <div className="glass-card code-page-main-card code-committers-card">
        <div className="code-committers-tabs">
          <button
            type="button"
            onClick={() => handleTabChange('committers')}
            className={`code-committers-tab ${
              activeTab === 'committers' ? 'code-committers-tab--active' : ''
            }`}
          >
            <Users size={14} />
            Committer 名单
          </button>
          <button
            type="button"
            onClick={() => handleTabChange('gate-logs')}
            className={`code-committers-tab ${
              activeTab === 'gate-logs' ? 'code-committers-tab--active' : ''
            }`}
          >
            <History size={14} />
            门禁拦截日志
          </button>
        </div>

        {activeTab === 'committers' && (
          <>
            <CommitterFilterBar
              isSuperAdmin={isSuperAdmin}
              syncing={syncing}
              searchQuery={searchQuery}
              statusFilter={statusFilter}
              positionTypeFilter={positionTypeFilter}
              departmentFilter={departmentFilter}
              positionTypes={filterOptions.position_types}
              departments={filterOptions.departments}
              onSync={handleSync}
              onOpenCreate={() => {
                setCreateFormOpen(true)
                setFormData(INITIAL_CREATE_FORM)
              }}
              onSearchChange={(val) => {
                setSearchQuery(val)
                setCurrentPage(1)
              }}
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
          </>
        )}

        {activeTab === 'gate-logs' && (
          <MergeGateLogsTab apiBase={apiBase} token={token} isSuperAdmin={isSuperAdmin} />
        )}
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
