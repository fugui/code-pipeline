import React, { useState, useEffect, useCallback } from 'react'
import {
  Pagination,
  usePagination,
  Drawer,
  StatusTag,
  MemberSearchSelect,
  Modal,
  DepartmentTreeSelect,
  getDepartmentDisplayPath,
  getShortDepartmentPath,
  resolveRepoWebUrl,
  type Department as CommonDepartment,
} from '@code/common'
import {
  Users, Plus, Search, Edit3, Trash2, Eye, RefreshCw,
  CheckCircle2, XCircle, Clock, History, ExternalLink,
  ChevronUp, ChevronDown
} from 'lucide-react'
import { ManagedCommitter, MergeGateLog, ChangeLogEntry, SyncResult } from '../types'
import { useSearchParams } from 'react-router-dom'
import { useToast } from '../components/Toast'

interface ManagedCommittersProps {
  isSuperAdmin?: boolean
  apiBase: string
  token: string
}

type TabType = 'committers' | 'gate-logs'

export const ManagedCommitters: React.FC<ManagedCommittersProps> = ({
  isSuperAdmin = false,
  apiBase,
  token
}) => {
  const { showToast } = useToast()
  const [searchParams, setSearchParams] = useSearchParams()
  const [activeTab, setActiveTab] = useState<TabType>(() => {
    const tab = searchParams.get('tab')
    return tab === 'gate-logs' ? 'gate-logs' : 'committers'
  })

  // Sync activeTab from URL (browser back/forward)
  useEffect(() => {
    const tab = searchParams.get('tab')
    const newTab: TabType = tab === 'gate-logs' ? 'gate-logs' : 'committers'
    if (newTab !== activeTab) {
      setActiveTab(newTab)
    }
  }, [searchParams])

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
 const [filterOptions, setFilterOptions] = useState<{ position_types: string[]; departments: CommonDepartment[] }>({ position_types: [], departments: [] })
 const { page: currentPage, pageSize, setPage: setCurrentPage } = usePagination({ defaultPageSize: 25 })

 // ── Drawer state ──
 const [detailCommitter, setDetailCommitter] = useState<ManagedCommitter | null>(null)
 const [editingCommitter, setEditingCommitter] = useState<ManagedCommitter | null>(null)
 const [createFormOpen, setCreateFormOpen] = useState(false)

 // ── Sync state ──
 const [syncing, setSyncing] = useState(false)

 // ── Gate logs state ──
 const [gateLogs, setGateLogs] = useState<MergeGateLog[]>([])
 const [gateLogTotal, setGateLogTotal] = useState(0)
 const [gateLogLoading, setGateLogLoading] = useState(false)
 const [gateLogFilter, setGateLogFilter] = useState({ username: '', passed: 'all', project_id: '' })
 const { page: logPage, pageSize: logPageSize, setPage: setLogPage } = usePagination({ defaultPageSize: 25 })

 // ── Clean gate logs state ──
 const [cleanDays, setCleanDays] = useState(30)
 const [cleaning, setCleaning] = useState(false)
 const [cleanModalOpen, setCleanModalOpen] = useState(false)

 // ── Create/Edit form state ──
  const [formData, setFormData] = useState<{ account: string; role: string; position_type: string; user_id: number | '' }>({ account: '', role: '', position_type: '', user_id: '' })

  const authHeaders = { 'Authorization': `Bearer ${token}` }

  const authFetch = useCallback((url: string, options: RequestInit = {}) => {
    return fetch(url, { ...options, headers: { ...options.headers, 'Authorization': `Bearer ${token}` } })
  }, [token])

// ═══ Fetch committers ═══
 const fetchCommitters = useCallback(async () => {
   setLoading(true)
   try {
     const params = new URLSearchParams()
     params.append('page', String(currentPage))
     params.append('page_size', String(pageSize))
     if (searchQuery) params.append('q', searchQuery)
     if (statusFilter !== 'all') params.append('status', statusFilter)
     if (positionTypeFilter !== 'all') params.append('position_type', positionTypeFilter)
     if (departmentFilter !== null) params.append('department_id', String(departmentFilter))
     params.append('sort', sortField)
     params.append('order', sortOrder)

     const res = await fetch(`${apiBase}/managed-repos/committers?${params.toString()}`, { headers: authHeaders })
     if (res.ok) {
       const data = await res.json()
       setCommitters(data.items || [])
       setTotal(data.total || 0)
     }
   } catch (err) {
     console.error('Failed to fetch committers:', err)
   } finally {
     setLoading(false)
   }
 }, [apiBase, token, currentPage, pageSize, searchQuery, statusFilter, positionTypeFilter, departmentFilter, sortField, sortOrder])

 // ═══ Fetch filter options (position types + departments) ═══
 useEffect(() => {
   fetch(`${apiBase}/managed-repos/committers/filter-options`, { headers: authHeaders })
     .then(res => res.json())
     .then(data => setFilterOptions({ position_types: data.position_types || [], departments: data.departments || [] }))
     .catch(err => console.error('Failed to fetch filter options:', err))
   // eslint-disable-next-line react-hooks/exhaustive-deps
 }, [apiBase, token])

 // ═══ Fetch gate logs ═══
  const fetchGateLogs = useCallback(async () => {
    setGateLogLoading(true)
    try {
      const params = new URLSearchParams()
      params.append('page', String(logPage))
      params.append('page_size', String(logPageSize))
      if (gateLogFilter.username) params.append('username', gateLogFilter.username)
      if (gateLogFilter.passed !== 'all') params.append('passed', gateLogFilter.passed)
      if (gateLogFilter.project_id) params.append('project_id', gateLogFilter.project_id)

      const res = await fetch(`${apiBase}/managed-repos/merge-gate-logs?${params.toString()}`, { headers: authHeaders })
      if (res.ok) {
        const data = await res.json()
        setGateLogs(data.items || [])
        setGateLogTotal(data.total || 0)
      }
    } catch (err) {
      console.error('Failed to fetch gate logs:', err)
    } finally {
      setGateLogLoading(false)
    }
  }, [apiBase, token, logPage, logPageSize, gateLogFilter])

  useEffect(() => {
    if (activeTab === 'committers') fetchCommitters()
  }, [fetchCommitters, activeTab])

  const handleSort = (field: string) => {
    if (sortField === field) {
      setSortOrder(prev => prev === 'asc' ? 'desc' : 'asc')
    } else {
      setSortField(field)
      setSortOrder('asc')
    }
    setCurrentPage(1)
  }

  const renderSortIcon = (field: string) => {
    if (sortField !== field) return <ChevronDown size={13} style={{ opacity: 0.25 }} />
    return sortOrder === 'asc' ? <ChevronUp size={13} /> : <ChevronDown size={13} />
  }

  useEffect(() => {
    if (activeTab === 'gate-logs') fetchGateLogs()
  }, [fetchGateLogs, activeTab])

  // ═══ Sync ═══
  const handleSync = async () => {
    setSyncing(true)
    try {
      const res = await fetch(`${apiBase}/managed-repos/committers/sync`, {
        method: 'POST',
        headers: { ...authHeaders, 'Content-Type': 'application/json' }
      })
      if (res.ok) {
        const result: SyncResult = await res.json()
        showToast(`同步完成: 新增 ${result.new}, 更新 ${result.updated}, 免职 ${result.dismissed}, 自动建用户 ${result.auto_created_users}`, 'success')
        fetchCommitters()
      } else if (res.status === 401) {
        showToast('SSO 会话已过期，请重新登录', 'error')
      } else if (res.status === 403) {
        showToast('仅超级管理员可执行同步操作', 'error')
      } else {
        const err = await res.json().catch(() => ({ error: '同步失败' }))
        showToast(`同步失败: ${err.error}`, 'error')
      }
    } catch (err) {
      showToast('同步请求失败', 'error')
    } finally {
      setSyncing(false)
    }
  }

  // ═══ Create ═══
  const handleCreate = async () => {
    if (!formData.account.trim()) {
      showToast('账号 ID 不能为空', 'error')
      return
    }
    try {
      const body: Record<string, unknown> = {
        account: formData.account.trim(),
        role: formData.role,
        position_type: formData.position_type
      }
      if (formData.user_id) body.user_id = formData.user_id

      const res = await fetch(`${apiBase}/managed-repos/committers`, {
        method: 'POST',
        headers: { ...authHeaders, 'Content-Type': 'application/json' },
        body: JSON.stringify(body)
      })
      if (res.ok) {
        showToast('任命成功', 'success')
        setCreateFormOpen(false)
        setFormData({ account: '', role: '', position_type: '', user_id: '' })
        fetchCommitters()
      } else {
        const err = await res.json().catch(() => ({ error: '任命失败' }))
        showToast(`任命失败: ${err.error}`, 'error')
      }
    } catch (err) {
      showToast('请求失败', 'error')
    }
  }

  // ═══ Update ═══
  const handleUpdate = async () => {
    if (!editingCommitter) return
    try {
      const body: Record<string, unknown> = {
        role: editingCommitter.role,
        position_type: editingCommitter.position_type,
        account: editingCommitter.account
      }
      if (editingCommitter.user_id) body.user_id = editingCommitter.user_id

      const res = await fetch(`${apiBase}/managed-repos/committers/${editingCommitter.id}`, {
        method: 'PUT',
        headers: { ...authHeaders, 'Content-Type': 'application/json' },
        body: JSON.stringify(body)
      })
      if (res.ok) {
        showToast('更新成功', 'success')
        setEditingCommitter(null)
        fetchCommitters()
      } else {
        const err = await res.json().catch(() => ({ error: '更新失败' }))
        showToast(`更新失败: ${err.error}`, 'error')
      }
    } catch (err) {
      showToast('请求失败', 'error')
    }
  }

  // ═══ Dismiss / Reactivate ═══
  const handleToggleStatus = async (committer: ManagedCommitter) => {
    const action = committer.status === 'active' ? 'dismiss' : 'reactivate'
    const label = action === 'dismiss' ? '免职' : '复任'
    try {
      const res = await fetch(`${apiBase}/managed-repos/committers/${committer.id}/${action}`, {
        method: 'POST',
        headers: authHeaders
      })
      if (res.ok) {
        showToast(`${label}成功`, 'success')
        fetchCommitters()
      } else {
        const err = await res.json().catch(() => ({ error: `${label}失败` }))
        showToast(`${label}失败: ${err.error}`, 'error')
      }
    } catch (err) {
      showToast('请求失败', 'error')
    }
  }

  // ═══ Delete ═══
  const handleDelete = async (committer: ManagedCommitter) => {
    if (!confirm(`确认删除 Committer ${committer.account}？此操作不可恢复。`)) return
    try {
      const res = await fetch(`${apiBase}/managed-repos/committers/${committer.id}`, {
        method: 'DELETE',
        headers: authHeaders
      })
      if (res.ok) {
        showToast('删除成功', 'success')
        fetchCommitters()
      } else {
        const err = await res.json().catch(() => ({ error: '删除失败' }))
        showToast(`删除失败: ${err.error}`, 'error')
      }
    } catch (err) {
      showToast('请求失败', 'error')
    }
  }

 // ═══ Render helpers ═══
const formatTime = (ts: string) => {
  if (!ts) return '-'
  try { return new Date(ts).toLocaleString('zh-CN') } catch { return ts }
}

const deriveAccount = (name: string, employeeId: string): string => {
  const firstLetter = (name.match(/[a-zA-Z]/) || [''])[0].toLowerCase()
  return firstLetter + employeeId
}

  const formatDate = (ts: string) => {
    if (!ts) return '-'
    try { return new Date(ts).toLocaleDateString('zh-CN') } catch { return ts }
  }

  const getDeptFullPath = (cm: ManagedCommitter) => {
    const dept = cm.user?.department
    if (!dept) return ''
    if (typeof dept === 'string') return dept
    return getDepartmentDisplayPath(dept)
  }

 const renderChangeLog = (log: ChangeLogEntry[] | undefined) => {
    if (!log || log.length === 0) return <span style={{ color: 'var(--text-secondary)' }}>无变更记录</span>
    return (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        {log.map((entry, i) => (
          <div key={i} style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, padding: '6px 10px', borderRadius: 6, background: 'var(--bg-secondary)' }}>
            {entry.action === 'appoint'
              ? <CheckCircle2 size={14} style={{ color: 'var(--color-success)' }} />
              : <XCircle size={14} style={{ color: 'var(--color-danger)' }} />}
            <span style={{ fontWeight: 600 }}>{entry.action === 'appoint' ? '任命' : '免职'}</span>
            <span style={{ color: 'var(--text-secondary)' }}>·</span>
            <span style={{ color: 'var(--text-secondary)' }}>{entry.source === 'star_sync' ? 'Star同步' : '手动'}</span>
            <span style={{ color: 'var(--text-secondary)' }}>·</span>
            <span style={{ color: 'var(--text-secondary)' }}>{formatTime(entry.operated_at)}</span>
            {entry.note && <span style={{ color: 'var(--text-secondary)' }}>· {entry.note}</span>}
          </div>
        ))}
      </div>
    )
  }

 // ═══ Clean gate logs ═══
 const handleExecuteClean = async () => {
   if (cleanDays <= 0) {
     showToast('保留天数必须大于 0', 'warning')
     return
   }
   setCleaning(true)
   try {
     const res = await fetch(`${apiBase}/managed-repos/merge-gate-logs?days=${cleanDays}`, {
       method: 'DELETE',
       headers: { 'Authorization': `Bearer ${token}` }
     })
     if (res.ok) {
       const data = await res.json()
       showToast(data.message || '门禁日志已成功清理', 'success')
       setCleanModalOpen(false)
       setLogPage(1)
       fetchGateLogs()
     } else {
       const errData = await res.json().catch(() => ({}))
       showToast(errData.error || '清理日志失败', 'error')
     }
   } catch {
     showToast('网络请求失败', 'error')
   } finally {
     setCleaning(false)
   }
 }

 // ═══ Render ═══

 // ═══ Render ═══
 return (
   <div style={{ display: 'flex', flexDirection: 'column', gap: 24 }}>
      {/* Content Card */}
      <div className="glass-card" style={{ padding: 24 }}>
        {/* Tabs */}
        <div style={{ display: 'flex', gap: '2rem', borderBottom: '1px solid var(--border-color)', marginBottom: 20 }}>
          <button
            onClick={() => handleTabChange('committers')}
            style={{
              background: 'transparent',
              border: 'none',
              padding: '0.75rem 0',
              fontWeight: 600,
              fontSize: '1rem',
              cursor: 'pointer',
              display: 'inline-flex',
              alignItems: 'center',
              gap: 6,
              color: activeTab === 'committers' ? 'var(--primary-color, #6366f1)' : 'var(--text-secondary)',
              borderBottom: activeTab === 'committers' ? '2px solid var(--primary-color, #6366f1)' : '2px solid transparent',
              marginBottom: '-1px',
            }}
          >
            <Users size={14} />
            Committer 名单
          </button>
          <button
            onClick={() => handleTabChange('gate-logs')}
            style={{
              background: 'transparent',
              border: 'none',
              padding: '0.75rem 0',
              fontWeight: 600,
              fontSize: '1rem',
              cursor: 'pointer',
              display: 'inline-flex',
              alignItems: 'center',
              gap: 6,
              color: activeTab === 'gate-logs' ? 'var(--primary-color, #6366f1)' : 'var(--text-secondary)',
              borderBottom: activeTab === 'gate-logs' ? '2px solid var(--primary-color, #6366f1)' : '2px solid transparent',
              marginBottom: '-1px',
            }}
          >
            <History size={14} />
            门禁拦截日志
          </button>
        </div>

       {/* ── Tab: Committers ── */}
       {activeTab === 'committers' && (
         <>
            {/* Action buttons */}
            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginBottom: 16 }}>
              <button
                className="btn btn-primary btn-small"
                onClick={handleSync}
                disabled={syncing}
                style={{ display: 'flex', alignItems: 'center', gap: 6 }}
              >
                <RefreshCw size={14} className={syncing ? 'animate-spin' : ''} />
                {syncing ? '同步中...' : 'Star 同步'}
              </button>
              {isSuperAdmin && (
                <button
                  className="btn btn-secondary btn-small"
                  onClick={() => { setCreateFormOpen(true); setFormData({ account: '', role: '', position_type: '', user_id: '' }) }}
                  style={{ display: 'flex', alignItems: 'center', gap: 6 }}
                >
                  <Plus size={14} />
                  手动任命
                </button>
              )}
            </div>
            {/* Filters */}
            <div style={{ display: 'flex', gap: 12, marginBottom: 20, alignItems: 'center', flexWrap: 'wrap' }}>
              <div style={{ position: 'relative', flex: 1, maxWidth: 320 }}>
                <Search size={16} style={{ position: 'absolute', left: 10, top: '50%', transform: 'translateY(-50%)', color: 'var(--text-secondary)' }} />
                <input
                  type="text"
                  className="input"
                  placeholder="搜索账号 ID / 角色..."
                  value={searchQuery}
                  onChange={e => { setSearchQuery(e.target.value); setCurrentPage(1) }}
                  style={{ paddingLeft: 34 }}
                />
              </div>
              <select
                className="input"
                value={statusFilter}
                onChange={e => { setStatusFilter(e.target.value); setCurrentPage(1) }}
                style={{ width: 140 }}
              >
                <option value="all">全部状态</option>
                <option value="active">在任</option>
                <option value="deactive">已免职</option>
              </select>
              <select
                className="input"
                value={positionTypeFilter}
                onChange={e => { setPositionTypeFilter(e.target.value); setCurrentPage(1) }}
                style={{ width: 150 }}
              >
                <option value="all">全部岗位类型</option>
                {filterOptions.position_types.map(pt => (
                  <option key={pt} value={pt}>{pt}</option>
                ))}
              </select>
              <DepartmentTreeSelect
                departments={filterOptions.departments}
                value={departmentFilter}
                onChange={val => { setDepartmentFilter(val); setCurrentPage(1) }}
                includeUnassigned
                unassignedLabel="未分配部门"
                placeholder="全部部门"
                style={{ minWidth: 200 }}
              />
            </div>

            {/* Table */}
            {loading ? (
              <div style={{ padding: 40, textAlign: 'center', color: 'var(--text-secondary)' }}>
                <RefreshCw size={32} className="animate-spin" style={{ opacity: 0.4, marginBottom: 8 }} />
                <p style={{ margin: 0, fontSize: 14 }}>加载中...</p>
              </div>
            ) : committers.length === 0 ? (
              <div style={{ padding: 40, textAlign: 'center', color: 'var(--text-secondary)' }}>
                <Users size={32} style={{ opacity: 0.4, marginBottom: 8 }} />
                <p style={{ margin: 0, fontSize: 14 }}>暂无 Committer 数据</p>
              </div>
            ) : (
              <>
                <div style={{ overflowX: 'auto' }}>
                  <table className="table" style={{ width: '100%' }}>
                    <thead>
                     <tr>
                       <th>账号 ID</th>
                       <th>姓名</th>
                        <th style={{ cursor: 'pointer', userSelect: 'none', whiteSpace: 'nowrap' }} onClick={() => handleSort('department')}>部门 {renderSortIcon('department')}</th>
                       <th style={{ cursor: 'pointer', userSelect: 'none', whiteSpace: 'nowrap' }} onClick={() => handleSort('role')}>角色 {renderSortIcon('role')}</th>
                       <th>岗位类型</th>
                       <th style={{ cursor: 'pointer', userSelect: 'none', whiteSpace: 'nowrap' }} onClick={() => handleSort('status')}>状态 {renderSortIcon('status')}</th>
                       <th style={{ cursor: 'pointer', userSelect: 'none', whiteSpace: 'nowrap' }} onClick={() => handleSort('appointed_at')}>任命时间 {renderSortIcon('appointed_at')}</th>
                       <th style={{ textAlign: 'right' }}>操作</th>
                     </tr>
                   </thead>
                   <tbody>
                     {committers.map(cm => (
                       <tr key={cm.id}>
                         <td style={{ fontFamily: 'var(--font-mono)', fontSize: 13 }}>{cm.account}</td>
                         <td>{cm.user?.name || '-'}</td>
                         <td title={getDeptFullPath(cm) || undefined}>
                           {(() => {
                             const fullPath = getDeptFullPath(cm)
                             return fullPath ? getShortDepartmentPath(fullPath, 2) : '-'
                           })()}
                         </td>
                         <td>{cm.role || '-'}</td>
                         <td>{cm.position_type || '-'}</td>
                          <td>
                            <StatusTag
                              status={cm.status === 'active' ? 'success' : 'neutral'}
                              text={cm.status === 'active' ? '在任' : '已免职'}
                              size="sm"
                            />
                          </td>
                          <td style={{ color: 'var(--text-secondary)', fontSize: 12 }}>{formatDate(cm.appointed_at)}</td>
                          <td style={{ textAlign: 'right' }}>
                            <div style={{ display: 'flex', gap: 6, justifyContent: 'flex-end', alignItems: 'center' }}>
                              <button className="btn btn-secondary btn-small" title="详情" onClick={() => setDetailCommitter(cm)}>
                                <Eye size={14} />
                              </button>
                              {isSuperAdmin && (
                                <>
                                  <button className="btn btn-secondary btn-small" title="编辑" onClick={() => setEditingCommitter(cm)}>
                                    <Edit3 size={14} />
                                  </button>
                                  <button
                                    className="btn btn-secondary btn-small"
                                    title={cm.status === 'active' ? '免职' : '复任'}
                                    onClick={() => handleToggleStatus(cm)}
                                  >
                                    {cm.status === 'active' ? <XCircle size={14} /> : <CheckCircle2 size={14} />}
                                  </button>
                                  <button className="btn btn-secondary btn-small" title="删除" onClick={() => handleDelete(cm)}>
                                    <Trash2 size={14} />
                                  </button>
                                </>
                              )}
                            </div>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>

                {total > 0 && (
                  <div style={{ marginTop: 16 }}>
                    <Pagination
                      totalItems={total}
                      page={currentPage}
                      pageSize={pageSize}
                      onPageChange={setCurrentPage}
                    />
                  </div>
                )}
              </>
            )}
          </>
        )}

        {/* ── Tab: Gate Logs ── */}
        {activeTab === 'gate-logs' && (
          <>
            {/* Filters */}
            <div style={{ display: 'flex', gap: 12, marginBottom: 20, alignItems: 'center', flexWrap: 'wrap' }}>
              <input
                type="text"
                className="input"
                placeholder="用户名..."
                value={gateLogFilter.username}
                onChange={e => { setGateLogFilter(prev => ({ ...prev, username: e.target.value })); setLogPage(1) }}
                style={{ maxWidth: 200 }}
              />
              <select
                className="input"
                value={gateLogFilter.passed}
                onChange={e => { setGateLogFilter(prev => ({ ...prev, passed: e.target.value })); setLogPage(1) }}
                style={{ width: 140 }}
              >
                <option value="all">全部结果</option>
                <option value="true">通过</option>
                <option value="false">拒绝</option>
              </select>
              <input
                type="text"
                className="input"
                placeholder="仓库名称..."
                value={gateLogFilter.project_id}
                onChange={e => { setGateLogFilter(prev => ({ ...prev, project_id: e.target.value })); setLogPage(1) }}
                style={{ maxWidth: 140 }}
              />
              {isSuperAdmin && (
                <button
                  onClick={() => setCleanModalOpen(true)}
                  style={{
                    marginLeft: 'auto',
                    padding: '0.45rem 0.75rem',
                    fontSize: '0.875rem',
                    fontWeight: 500,
                    color: 'var(--danger-color, #ef4444)',
                    background: 'rgba(239, 68, 68, 0.1)',
                    border: '1px solid rgba(239, 68, 68, 0.25)',
                    borderRadius: '6px',
                    cursor: 'pointer',
                    display: 'flex',
                    alignItems: 'center',
                    gap: '0.3rem',
                    transition: 'background 0.15s ease',
                  }}
                  onMouseEnter={e => (e.currentTarget.style.background = 'rgba(239, 68, 68, 0.18)')}
                  onMouseLeave={e => (e.currentTarget.style.background = 'rgba(239, 68, 68, 0.1)')}
                >
                  <Trash2 size={14} />
                  清理历史日志
                </button>
              )}
            </div>

            {gateLogLoading ? (
              <div style={{ padding: 40, textAlign: 'center', color: 'var(--text-secondary)' }}>
                <RefreshCw size={32} className="animate-spin" style={{ opacity: 0.4, marginBottom: 8 }} />
                <p style={{ margin: 0, fontSize: 14 }}>加载中...</p>
              </div>
            ) : gateLogs.length === 0 ? (
              <div style={{ padding: 40, textAlign: 'center', color: 'var(--text-secondary)' }}>
                <History size={32} style={{ opacity: 0.4, marginBottom: 8 }} />
                <p style={{ margin: 0, fontSize: 14 }}>暂无门禁日志</p>
              </div>
            ) : (
              <>
                <div style={{ overflowX: 'auto' }}>
                  <table className="table" style={{ width: '100%' }}>
                    <thead>
                      <tr>
                        <th>时间</th>
                        <th>代码仓</th>
                        <th>MR IID</th>
                        <th>用户</th>
                        <th>结果</th>
                        <th>拦截器</th>
                        <th>消息</th>
                      </tr>
                    </thead>
                    <tbody>
                      {gateLogs.map(log => {
                        const repoWebUrl = resolveRepoWebUrl(log.repo_url)
                        const mrUrl = repoWebUrl ? `${repoWebUrl.replace(/\.git$/, '')}/-/merge_requests/${log.mr_iid}` : ''
                        return (
                        <tr key={log.id}>
                          <td style={{ color: 'var(--text-secondary)', fontSize: 12 }}>{formatTime(log.created_at)}</td>
                          <td style={{ fontSize: 13 }}>
                            {log.repo_name ? (
                              repoWebUrl ? (
                                <a
                                  href={repoWebUrl}
                                  target="_blank"
                                  rel="noopener noreferrer"
                                  style={{ color: 'var(--text-main)', textDecoration: 'none', display: 'inline-flex', alignItems: 'center', gap: 4, transition: 'color 0.15s ease' }}
                                  onMouseEnter={e => (e.currentTarget.style.color = '#6366f1')}
                                  onMouseLeave={e => (e.currentTarget.style.color = 'var(--text-main)')}
                                  title={repoWebUrl}
                                >
                                  <span>{log.repo_name}</span>
                                  <ExternalLink size={12} style={{ opacity: 0.6 }} />
                                </a>
                              ) : (
                                <span>{log.repo_name}</span>
                              )
                            ) : (
                              <span style={{ color: 'var(--text-secondary)' }}>{log.project_id}</span>
                            )}
                          </td>
                          <td style={{ fontSize: 13 }}>
                            {mrUrl ? (
                              <a
                                href={mrUrl}
                                target="_blank"
                                rel="noopener noreferrer"
                                style={{ color: 'var(--text-main)', textDecoration: 'none', display: 'inline-flex', alignItems: 'center', gap: 4, fontFamily: 'var(--font-mono)', transition: 'color 0.15s ease' }}
                                onMouseEnter={e => (e.currentTarget.style.color = '#6366f1')}
                                onMouseLeave={e => (e.currentTarget.style.color = 'var(--text-main)')}
                                title={`打开 MR !${log.mr_iid}`}
                              >
                                <span>!{log.mr_iid}</span>
                                <ExternalLink size={12} style={{ opacity: 0.6 }} />
                              </a>
                            ) : (
                              <span style={{ fontFamily: 'var(--font-mono)' }}>!{log.mr_iid}</span>
                            )}
                          </td>
                          <td style={{ fontSize: 13 }}>
                            {log.user_name ? (
                              <span>{log.user_name}{log.employee_id ? ` (${log.employee_id})` : ''}</span>
                            ) : (
                              <span style={{ fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>{log.username}</span>
                            )}
                          </td>
                          <td>
                            <StatusTag
                              status={log.passed ? 'success' : 'error'}
                              text={log.passed ? '通过' : '拒绝'}
                              size="sm"
                            />
                          </td>
                          <td style={{ fontSize: 13 }}>{log.interceptor || '-'}</td>
                          <td style={{ fontSize: 13, maxWidth: 300, overflow: 'hidden', textOverflow: 'ellipsis' }}>{log.message || '-'}</td>
                        </tr>
                        )
                      })}
                    </tbody>
                  </table>
                </div>

                {gateLogTotal > 0 && (
                  <div style={{ marginTop: 16 }}>
                    <Pagination
                      totalItems={gateLogTotal}
                      page={logPage}
                      pageSize={logPageSize}
                      onPageChange={setLogPage}
                    />
                  </div>
                )}
              </>
            )}
          </>
        )}
      </div>

      {/* ── Detail Drawer ── */}
      <Drawer
        open={!!detailCommitter}
        onClose={() => setDetailCommitter(null)}
        title="Committer 详情"
        width={480}
      >
        {detailCommitter && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
            <div>
              <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>账号 ID</label>
              <div style={{ fontFamily: 'var(--font-mono)', fontWeight: 600 }}>{detailCommitter.account}</div>
            </div>
            <div>
              <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>关联用户</label>
              <div>{detailCommitter.user?.name || '-'} {detailCommitter.user?.email ? `(${detailCommitter.user.email})` : ''}</div>
            </div>
           <div style={{ display: 'flex', gap: 24 }}>
             <div>
               <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>角色</label>
               <div>{detailCommitter.role || '-'}</div>
             </div>
             <div>
               <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>岗位类型</label>
               <div>{detailCommitter.position_type || '-'}</div>
             </div>
              <div>
                <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>部门</label>
                <div>{getDeptFullPath(detailCommitter) || '-'}</div>
              </div>
           </div>
           <div style={{ display: 'flex', gap: 24 }}>
             <div>
               <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>状态</label>
               <div>
                 <StatusTag
                   status={detailCommitter.status === 'active' ? 'success' : 'neutral'}
                    text={detailCommitter.status === 'active' ? '在任' : '已免职'}
                    size="sm"
                  />
                </div>
              </div>
              <div>
                <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>External ID</label>
                <div>{detailCommitter.external_id || '-'}</div>
              </div>
            </div>
            <div style={{ display: 'flex', gap: 24 }}>
              <div>
                <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>任命时间</label>
                <div style={{ fontSize: 13 }}>{formatTime(detailCommitter.appointed_at)}</div>
              </div>
              <div>
                <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>免职时间</label>
                <div style={{ fontSize: 13 }}>{detailCommitter.dismissed_at ? formatTime(detailCommitter.dismissed_at) : '-'}</div>
              </div>
            </div>
            <div>
              <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)', display: 'flex', alignItems: 'center', gap: 4, marginBottom: 8 }}>
                <Clock size={12} /> 变更历史
              </label>
              {renderChangeLog(detailCommitter.change_log)}
            </div>
          </div>
        )}
      </Drawer>

      {/* ── Edit Drawer ── */}
      <Drawer
        open={!!editingCommitter}
        onClose={() => setEditingCommitter(null)}
        title="编辑 Committer"
        width={480}
        footer={
          <>
            <button className="btn btn-secondary" onClick={() => setEditingCommitter(null)}>取消</button>
            <button className="btn btn-primary" onClick={handleUpdate}>保存</button>
          </>
        }
      >
       {editingCommitter && (
         <div style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
           <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>账号 ID</label>
              <input type="text" className="code-input" style={{ width: '100%' }} value={editingCommitter.account} disabled />
           </div>
           <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>关联用户</label>
              <MemberSearchSelect
                value={editingCommitter.user_id || ''}
                onChange={(uid, user) => {
                  if (user && user.name && user.employee_id) {
                    const derivedAccount = deriveAccount(user.name, user.employee_id)
                    setEditingCommitter(prev => ({ ...prev!, user_id: uid || undefined, account: derivedAccount }))
                  } else {
                    setEditingCommitter(prev => ({ ...prev!, user_id: uid || undefined }))
                  }
                }}
                fetchFn={authFetch}
                searchEndpoint={`${apiBase}/users`}
                meEndpoint={`${apiBase}/me`}
              />
           </div>
           <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>角色</label>
              <input
                type="text"
                className="code-input"
                style={{ width: '100%' }}
                value={editingCommitter.role}
                onChange={e => setEditingCommitter(prev => ({ ...prev!, role: e.target.value }))}
              />
           </div>
           <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>岗位类型</label>
              <input
                type="text"
                className="code-input"
                style={{ width: '100%' }}
                value={editingCommitter.position_type}
                onChange={e => setEditingCommitter(prev => ({ ...prev!, position_type: e.target.value }))}
              />
           </div>
          </div>
        )}
      </Drawer>

     {/* ── Create Drawer ── */}
     <Drawer
       open={createFormOpen}
       onClose={() => setCreateFormOpen(false)}
       title="手动任命 Committer"
       width={480}
       footer={
         <>
           <button className="btn btn-secondary" onClick={() => setCreateFormOpen(false)}>取消</button>
           <button className="btn btn-primary" onClick={handleCreate}>任命</button>
         </>
       }
     >
       <div style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>账号 ID <span style={{ color: '#ef4444' }}>*</span></label>
            <input
              type="text"
              className="code-input"
              style={{ width: '100%' }}
              placeholder={formData.user_id ? '由关联用户自动生成' : '如 x00017108'}
              value={formData.account}
              disabled={!!formData.user_id}
              onChange={e => setFormData(prev => ({ ...prev, account: e.target.value }))}
            />
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>关联用户</label>
            <MemberSearchSelect
              value={formData.user_id}
              onChange={(uid, user) => {
                if (user && user.name && user.employee_id) {
                  const derivedAccount = deriveAccount(user.name, user.employee_id)
                  setFormData(prev => ({ ...prev, user_id: uid, account: derivedAccount }))
                } else {
                  setFormData(prev => ({ ...prev, user_id: uid }))
                }
              }}
              fetchFn={authFetch}
              searchEndpoint={`${apiBase}/users`}
              meEndpoint={`${apiBase}/me`}
            />
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>角色</label>
            <input
              type="text"
              className="code-input"
              style={{ width: '100%' }}
              placeholder="如 Committer"
              value={formData.role}
              onChange={e => setFormData(prev => ({ ...prev, role: e.target.value }))}
            />
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>岗位类型</label>
            <input
              type="text"
              className="code-input"
              style={{ width: '100%' }}
              placeholder="如 软件开发"
              value={formData.position_type}
              onChange={e => setFormData(prev => ({ ...prev, position_type: e.target.value }))}
            />
          </div>
        </div>
      </Drawer>

      {/* ── Clean Gate Logs Modal ── */}
      <Modal
        open={cleanModalOpen}
        onClose={() => setCleanModalOpen(false)}
        title="清理门禁拦截日志"
        width="sm"
        footer={
          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '0.75rem' }}>
            <button
              type="button"
              onClick={() => setCleanModalOpen(false)}
              disabled={cleaning}
              style={{
                padding: '0.55rem 1.1rem',
                border: '1px solid var(--border-color, #cbd5e1)',
                borderRadius: '6px',
                background: 'transparent',
                color: 'var(--text-color)',
                cursor: 'pointer',
              }}
            >
              取消
            </button>
            <button
              type="button"
              onClick={handleExecuteClean}
              disabled={cleaning}
              style={{
                padding: '0.55rem 1.1rem',
                border: 'none',
                borderRadius: '6px',
                background: '#ef4444',
                color: '#ffffff',
                fontWeight: 600,
                cursor: cleaning ? 'not-allowed' : 'pointer',
                opacity: cleaning ? 0.7 : 1,
              }}
            >
              {cleaning ? '正在清理...' : '确认执行清理'}
            </button>
          </div>
        }
      >
        <p style={{ fontSize: '0.875rem', color: 'var(--text-secondary)', lineHeight: 1.5, margin: '0 0 1.25rem 0' }}>
          清理将永久删除指定天数之前的门禁拦截日志记录，此操作不可撤销。
        </p>
        <div>
          <label style={{ display: 'block', fontSize: '0.85rem', fontWeight: 500, color: 'var(--text-color)', marginBottom: '0.5rem' }}>
            保留最近天数：
          </label>
          <div style={{ display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
            <input
              type="number"
              min="1"
              max="3650"
              value={cleanDays}
              onChange={e => setCleanDays(Math.max(1, parseInt(e.target.value) || 1))}
              style={{
                flex: 1,
                padding: '0.6rem 0.8rem',
                border: '1px solid var(--border-color, #cbd5e1)',
                borderRadius: '6px',
                background: 'var(--bg-color, #f8fafc)',
                color: 'var(--text-color)',
                fontSize: '0.9rem',
              }}
            />
            <span style={{ fontSize: '0.875rem', color: 'var(--text-secondary)' }}>天以前的记录将被删除</span>
          </div>
        </div>
      </Modal>
    </div>
  )
}
