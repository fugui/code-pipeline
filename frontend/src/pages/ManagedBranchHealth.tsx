import React, { useCallback, useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import {
  AlertTriangle,
  ArrowDownAZ,
  ArrowDownWideNarrow,
  CheckCircle2,
  Filter,
  FolderGit2,
  GitBranch,
  Hand,
  Layers,
  RefreshCw,
  RotateCcw,
  Search,
  Send,
  Server,
  Trash2,
  X,
} from 'lucide-react'
import { EmptyState, useConfirm, useToast } from '@code/common'
import { ExternalRepoLink } from '../components/RepoExternalLink'
import { deriveBranchWebUrl, deriveGroupWebUrl, normalizeRepoWebUrl } from '../utils/repoLinks'
import type { BranchAuditItem, ManagedRepository } from '../types'
import {
  cleanupManagedRepoBranches,
  getErrorMessage,
  getManagedRepoBranchesAudit,
  listManagedRepos,
  notifyManagedRepoBranchOwner,
} from '../api'
import { usePipelineNavigate } from '../utils/routing'
import { BatchCleanupPanel } from './managed-branch-health/BatchCleanupPanel'
import { BranchClaimsPanel } from './managed-branch-health/BranchClaimsPanel'
import './ManagedBranchHealth.css'

interface ManagedBranchHealthProps {
  isAdmin?: boolean
  isEmbedded?: boolean
  apiBase: string
  token: string
}

type BranchStatusFilter = 'all' | 'unmerged_stale' | 'merged_stale' | 'active'
type RepoSortMode = 'stale_desc' | 'name_asc'
type BranchHealthTab = 'audit' | 'cleanup' | 'claims'

function getRepoStaleCount(repo: ManagedRepository): number {
  return (repo.stale_unmerged_count || 0) + (repo.stale_merged_count || 0)
}

function normalizeBranchStatus(status: string): 'unmerged_stale' | 'merged_stale' | 'active' {
  if (status === 'merged_stale' || status === 'stale_merged') return 'merged_stale'
  if (status === 'unmerged_stale' || status === 'stale_unmerged') return 'unmerged_stale'
  return 'active'
}

export const ManagedBranchHealth: React.FC<ManagedBranchHealthProps> = ({
  isAdmin = true,
  isEmbedded = false,
  apiBase,
  token,
}) => {
  const { navigateModule } = usePipelineNavigate()
  const { showToast } = useToast()
  const confirmDialog = useConfirm()
  const [searchParams, setSearchParams] = useSearchParams()

  const rawTab = searchParams.get('tab')
  const claimTokenParam = searchParams.get('claim_token') || ''
  const resolveTab = (raw: string | null): BranchHealthTab => {
    if (raw === 'claims') return 'claims'
    if (raw === 'cleanup' && isAdmin) return 'cleanup'
    return 'audit'
  }
  const [pageTab, setPageTab] = useState<BranchHealthTab>(() => resolveTab(rawTab))

  useEffect(() => {
    if (rawTab === 'claims' || (rawTab === 'cleanup' && isAdmin) || rawTab === 'audit') {
      setPageTab(rawTab)
    }
  }, [rawTab, isAdmin])

  const switchPageTab = (nextTab: BranchHealthTab) => {
    setPageTab(nextTab)
    const next = new URLSearchParams(searchParams)
    next.set('tab', nextTab)
    if (nextTab !== 'claims') {
      next.delete('claim_token')
    }
    setSearchParams(next, { replace: true })
  }

  const [repos, setRepos] = useState<ManagedRepository[]>([])
  const [loading, setLoading] = useState(false)
  const [repoSearchQuery, setRepoSearchQuery] = useState('')
  const [onlyStaleRepos, setOnlyStaleRepos] = useState(true)
  const [repoSortMode, setRepoSortMode] = useState<RepoSortMode>('stale_desc')

  // 当前选中仓库及分支审计明细
  const [activeRepoID, setActiveRepoID] = useState<number | null>(null)
  const [branches, setBranches] = useState<BranchAuditItem[]>([])
  const [loadingBranches, setLoadingBranches] = useState(false)
  const [selectedBranchNames, setSelectedBranchNames] = useState<string[]>([])
  const [branchStatusFilter, setBranchStatusFilter] = useState<BranchStatusFilter>('all')
  const [branchSearchQuery, setBranchSearchQuery] = useState('')
  const [isCleaning, setIsCleaning] = useState(false)

  const fetchRepos = useCallback(async () => {
    setLoading(true)
    try {
      const data = await listManagedRepos({ include_hidden: false }, { apiBase, token })
      const list = Array.isArray(data) ? data : []
      setRepos(list)
    } catch (err) {
      console.error('Failed to fetch repos:', err)
      showToast(getErrorMessage(err, '获取被管代码仓列表失败'), 'error')
    } finally {
      setLoading(false)
    }
  }, [apiBase, token, showToast])

  const fetchBranchAudit = useCallback(
    async (repoID: number) => {
      setLoadingBranches(true)
      try {
        const data = await getManagedRepoBranchesAudit(repoID, undefined, { apiBase, token })
        setBranches(Array.isArray(data) ? data : [])
      } catch (err) {
        console.error('Failed to fetch branch audit:', err)
        showToast(getErrorMessage(err, '获取分支健康诊断失败'), 'error')
      } finally {
        setLoadingBranches(false)
      }
    },
    [apiBase, token, showToast],
  )

  useEffect(() => {
    fetchRepos()
  }, [fetchRepos])

  useEffect(() => {
    setSelectedBranchNames([])
    setBranchStatusFilter('all')
    setBranchSearchQuery('')
    if (activeRepoID) {
      fetchBranchAudit(activeRepoID)
    } else {
      setBranches([])
    }
  }, [activeRepoID, fetchBranchAudit])

  const handleSelectRepo = useCallback((repoID: number) => {
    setActiveRepoID(repoID)
  }, [])

  const handleNotifyOwner = async (repoID: number) => {
    try {
      await notifyManagedRepoBranchOwner(repoID, undefined, { apiBase, token })
      showToast('已向代码仓负责人发送沉淀分支清理催办通知', 'success')
    } catch (err) {
      showToast(getErrorMessage(err, '催办通知发送失败'), 'error')
    }
  }

  const handleCleanupSelected = async () => {
    if (!activeRepoID || selectedBranchNames.length === 0) return

    const ok = await confirmDialog({
      title: '确认物理清理分支',
      content: `确定要物理清理这 ${selectedBranchNames.length} 个已合并分支吗？此操作不可逆！`,
      type: 'danger',
      confirmText: '确认清理',
    })
    if (!ok) return

    setIsCleaning(true)
    try {
      await cleanupManagedRepoBranches(activeRepoID, selectedBranchNames, { apiBase, token })
      showToast(`成功清理 ${selectedBranchNames.length} 个分支`, 'success')
      setSelectedBranchNames([])
      await fetchBranchAudit(activeRepoID)
      await fetchRepos()
    } catch (err) {
      showToast(`清理失败: ${getErrorMessage(err, '未知错误')}`, 'error')
    } finally {
      setIsCleaning(false)
    }
  }

  const handleGoToHub = useCallback(() => {
    navigateModule('/managed-repos/hub')
  }, [navigateModule])

  const handleResetBranchFilters = useCallback(() => {
    setBranchStatusFilter('all')
    setBranchSearchQuery('')
  }, [])

  const staleRepoCount = useMemo(
    () => repos.filter(repo => getRepoStaleCount(repo) > 0).length,
    [repos],
  )

  const filteredRepos = useMemo(() => {
    const query = repoSearchQuery.trim().toLowerCase()
    const matched = repos.filter(repo => {
      if (onlyStaleRepos && getRepoStaleCount(repo) === 0) return false
      if (!query) return true
      const nameMatch = repo.name.toLowerCase().includes(query)
      const pathMatch = (repo.group?.full_path || '').toLowerCase().includes(query)
      return nameMatch || pathMatch
    })
    return [...matched].sort((a, b) => {
      if (repoSortMode === 'stale_desc') {
        const diff = getRepoStaleCount(b) - getRepoStaleCount(a)
        if (diff !== 0) return diff
      }
      return a.name.localeCompare(b.name, 'zh-CN')
    })
  }, [repos, repoSearchQuery, onlyStaleRepos, repoSortMode])

  useEffect(() => {
    setActiveRepoID(prev => {
      if (prev && filteredRepos.some(r => r.id === prev)) {
        return prev
      }
      return filteredRepos[0]?.id ?? null
    })
  }, [filteredRepos])

  const branchStats = useMemo(() => {
    const stats = {
      total: branches.length,
      unmerged_stale: 0,
      merged_stale: 0,
      active: 0,
    }
    for (const b of branches) {
      const normalized = normalizeBranchStatus(b.status)
      stats[normalized] += 1
    }
    return stats
  }, [branches])

  const filteredBranches = useMemo(() => {
    const query = branchSearchQuery.trim().toLowerCase()
    return branches.filter(b => {
      if (branchStatusFilter !== 'all' && normalizeBranchStatus(b.status) !== branchStatusFilter) {
        return false
      }
      if (!query) return true
      const branchMatch = b.branch_name.toLowerCase().includes(query)
      const author = (b.last_author || b.last_commit_author || '').toLowerCase()
      return branchMatch || author.includes(query)
    })
  }, [branches, branchStatusFilter, branchSearchQuery])

  const selectableBranchNames = useMemo(
    () => filteredBranches.filter(b => Boolean(b.is_merged)).map(b => b.branch_name),
    [filteredBranches],
  )

  const isAllSelectableChecked =
    selectableBranchNames.length > 0 &&
    selectableBranchNames.every(name => selectedBranchNames.includes(name))

  const handleToggleSelectAll = (checked: boolean) => {
    if (checked) {
      setSelectedBranchNames(prev => Array.from(new Set([...prev, ...selectableBranchNames])))
    } else {
      setSelectedBranchNames(prev => prev.filter(name => !selectableBranchNames.includes(name)))
    }
  }

  const toggleSelectBranch = (bName: string) => {
    setSelectedBranchNames(prev =>
      prev.includes(bName) ? prev.filter(b => b !== bName) : [...prev, bName],
    )
  }

  const selectedRepo = useMemo(
    () => filteredRepos.find(r => r.id === activeRepoID) ?? null,
    [filteredRepos, activeRepoID],
  )

  const isAllReposHealthy =
    onlyStaleRepos && !repoSearchQuery.trim() && repos.length > 0 && staleRepoCount === 0

  const handleResetRepoFilters = useCallback(() => {
    setRepoSearchQuery('')
    setOnlyStaleRepos(false)
  }, [])

  const filterChips: Array<{
    key: BranchStatusFilter
    label: string
    count: number
    variant: '' | 'danger' | 'warning' | 'success'
  }> = [
    { key: 'all', label: '全部', count: branchStats.total, variant: '' },
    {
      key: 'unmerged_stale',
      label: '僵尸未合并',
      count: branchStats.unmerged_stale,
      variant: 'danger',
    },
    {
      key: 'merged_stale',
      label: '已合并待清理',
      count: branchStats.merged_stale,
      variant: 'warning',
    },
    { key: 'active', label: '活跃分支', count: branchStats.active, variant: 'success' },
  ]

  const tableColCount = isAdmin ? 6 : 5

  return (
    <div className="code-branch-health-shell">
      <div className="code-card code-branch-health-top-tabs">
        <div className="code-branch-health-top-tab-group">
          <button
            type="button"
            onClick={() => switchPageTab('audit')}
            className={`btn btn-small ${pageTab === 'audit' ? 'btn-primary' : 'btn-secondary'}`}
          >
            <GitBranch size={14} /> 单仓分支审计
          </button>
          {isAdmin && (
            <button
              type="button"
              onClick={() => switchPageTab('cleanup')}
              className={`btn btn-small ${pageTab === 'cleanup' ? 'btn-primary' : 'btn-secondary'}`}
            >
              <Layers size={14} /> 跨仓批量清理编排 (R3)
            </button>
          )}
          <button
            type="button"
            onClick={() => switchPageTab('claims')}
            className={`btn btn-small ${pageTab === 'claims' ? 'btn-primary' : 'btn-secondary'}`}
          >
            <Hand size={14} /> 未合并分支认领台账 (R4)
          </button>
        </div>
      </div>

      {pageTab === 'cleanup' && isAdmin ? (
        <BatchCleanupPanel apiBase={apiBase} token={token} />
      ) : pageTab === 'claims' ? (
        <BranchClaimsPanel
          isAdmin={isAdmin}
          apiBase={apiBase}
          token={token}
          initialClaimToken={claimTokenParam}
        />
      ) : (
        <div
          className={`code-split-layout${isEmbedded ? ' code-split-layout--embedded' : ''} code-branch-health-layout code-branch-health-split-body`}
        >
      {/* 左侧代码仓导航栏 */}
      <aside className="code-card code-split-sidebar code-branch-health-sidebar">
        <div className="flex-between code-branch-health-sidebar-header">
          <div className="code-branch-health-sidebar-heading">
            <h3 className="code-branch-health-sidebar-title">被管代码仓</h3>
            <span
              className="code-branch-health-sidebar-count"
              title={
                onlyStaleRepos || repoSearchQuery.trim()
                  ? `当前显示 ${filteredRepos.length} 个，共 ${repos.length} 个被管代码仓`
                  : `共 ${repos.length} 个被管代码仓`
              }
            >
              {onlyStaleRepos || repoSearchQuery.trim()
                ? `${filteredRepos.length}/${repos.length}`
                : repos.length}
            </span>
          </div>
          <div className="flex-center gap-xs">
            <button
              type="button"
              onClick={() =>
                setRepoSortMode(prev => (prev === 'stale_desc' ? 'name_asc' : 'stale_desc'))
              }
              className={`code-branch-health-icon-toggle${repoSortMode === 'stale_desc' ? ' code-branch-health-icon-toggle--active' : ''}`}
              aria-pressed={repoSortMode === 'stale_desc'}
              aria-label={
                repoSortMode === 'stale_desc'
                  ? '当前按待处理数量倒序，点击切换为按名称字母序'
                  : '当前按名称字母序，点击切换为按待处理数量倒序'
              }
              title={
                repoSortMode === 'stale_desc'
                  ? '当前：按待处理数量倒序，点击切换为按名称字母序'
                  : '当前：按名称字母序，点击切换为按待处理数量倒序'
              }
            >
              {repoSortMode === 'stale_desc' ? (
                <ArrowDownWideNarrow size={13} />
              ) : (
                <ArrowDownAZ size={13} />
              )}
            </button>
            <button
              type="button"
              onClick={() => setOnlyStaleRepos(prev => !prev)}
              className={`code-branch-health-icon-toggle${onlyStaleRepos ? ' code-branch-health-icon-toggle--active' : ''}`}
              aria-pressed={onlyStaleRepos}
              aria-label={onlyStaleRepos ? '显示全部代码仓' : '仅看待清理代码仓'}
              title={onlyStaleRepos ? '正在仅看待清理代码仓，点击显示全部' : '仅看待清理代码仓'}
            >
              <Filter size={13} />
            </button>
            <button
              type="button"
              onClick={fetchRepos}
              disabled={loading}
              className="code-branch-health-icon-toggle"
              aria-label="刷新代码仓列表"
              title="刷新代码仓列表"
            >
              <RefreshCw size={13} className={loading ? 'animate-spin' : ''} />
            </button>
          </div>
        </div>

        <div className="code-branch-health-search-wrap">
          <Search size={14} className="code-branch-health-search-icon" />
          <input
            type="text"
            placeholder="搜索代码仓名称或路径..."
            value={repoSearchQuery}
            onChange={(e) => setRepoSearchQuery(e.target.value)}
            className="code-input w-full code-branch-health-search-input"
            aria-label="搜索代码仓"
          />
          {repoSearchQuery && (
            <button
              type="button"
              onClick={() => setRepoSearchQuery('')}
              className="code-branch-health-search-clear"
              aria-label="清空代码仓搜索"
              title="清空搜索"
            >
              <X size={13} />
            </button>
          )}
        </div>

        <div className="flex-1 overflow-y-auto code-branch-health-repo-list">
          {loading && repos.length === 0 ? (
            <div className="code-branch-health-sidebar-empty">正在加载被管代码仓...</div>
          ) : filteredRepos.length === 0 ? (
            <div className="code-branch-health-sidebar-empty">
              {repos.length === 0
                ? '暂无被管代码仓，请先前往「代码仓大盘」引入分组或同步仓库'
                : isAllReposHealthy
                  ? '所有代码仓分支状态良好，暂无待清理仓库'
                  : '未找到符合筛选条件的代码仓'}
            </div>
          ) : (
            filteredRepos.map(repo => {
              const isActive = repo.id === activeRepoID
              const totalStale = getRepoStaleCount(repo)
              return (
                <button
                  type="button"
                  key={repo.id}
                  onClick={() => handleSelectRepo(repo.id)}
                  className={`code-branch-health-repo-item${isActive ? ' code-branch-health-repo-item--active' : ''}`}
                >
                  <div className="code-branch-health-repo-top">
                    <span className="code-branch-health-repo-name">{repo.name}</span>
                    {totalStale > 0 && (
                      <span className="code-badge code-badge--danger code-branch-health-stale-badge">
                        {totalStale} 待处理
                      </span>
                    )}
                  </div>
                  {repo.group?.full_path && (
                    <div className="text-truncate code-branch-health-repo-path">
                      {repo.group.full_path}
                    </div>
                  )}
                  <div className="code-branch-health-repo-meta">
                    <span>分支: {repo.branch_count || 0}</span>
                    <span>已合并沉淀: {repo.stale_merged_count || 0}</span>
                  </div>
                </button>
              )
            })
          )}
        </div>
      </aside>

      {/* 右侧独立纵向滚动主栏 */}
      <div className="code-split-main code-branch-health-main-col">
        {/* 顶部标题卡 */}
        <div className="code-card flex-between code-branch-health-header-card">
          <div className="code-branch-health-header-main">
            {selectedRepo ? (
              <>
                <h2 className="code-branch-health-header-title">
                  <Server size={18} className="code-branch-health-icon--primary" />
                  <ExternalRepoLink
                    href={normalizeRepoWebUrl(selectedRepo.http_url, selectedRepo.ssh_url)}
                    label={selectedRepo.name}
                    variant="heading"
                    iconSize={15}
                  />
                  <span className="code-badge code-badge--muted">
                    <ExternalRepoLink
                      href={deriveGroupWebUrl(selectedRepo.http_url, selectedRepo.ssh_url)}
                      label={selectedRepo.group?.full_path || '根组'}
                      variant="muted"
                      iconSize={11}
                    />
                  </span>
                  <span className="code-badge code-badge--primary">
                    主干: {selectedRepo.default_branch || 'master'}
                  </span>
                </h2>
                <p className="code-branch-health-header-subtitle">
                  全仓监控未合并僵尸分支与已合并待清理分支，支持一键催办田主或物理批量清理。
                </p>
              </>
            ) : (
              <>
                <h2 className="code-branch-health-header-title">分支健康度诊断与沉淀清理</h2>
                <p className="code-branch-health-header-subtitle">
                  全仓监控未合并僵尸分支与已合并待清理分支，支持一键催办田主或物理批量清理。
                </p>
              </>
            )}
          </div>

          <div className="flex-center gap-sm code-branch-health-header-actions">
            {selectedRepo ? (
              <>
                <button
                  type="button"
                  onClick={() => fetchBranchAudit(selectedRepo.id)}
                  disabled={loadingBranches}
                  className="btn btn-secondary code-branch-health-header-btn"
                  title="重新诊断当前代码仓分支状态"
                >
                  <RefreshCw size={14} className={loadingBranches ? 'animate-spin' : ''} />
                  刷新诊断
                </button>
                <button
                  type="button"
                  onClick={() => handleNotifyOwner(selectedRepo.id)}
                  className="btn btn-primary code-branch-health-header-btn"
                >
                  <Send size={14} /> 催办田主
                </button>
              </>
            ) : (
              <>
                <button
                  type="button"
                  onClick={fetchRepos}
                  disabled={loading}
                  className="btn btn-secondary code-branch-health-header-btn"
                >
                  <RefreshCw size={14} className={loading ? 'animate-spin' : ''} />
                  刷新列表
                </button>
                <button
                  type="button"
                  onClick={handleGoToHub}
                  className="btn btn-primary code-branch-health-header-btn"
                >
                  <FolderGit2 size={14} /> 前往代码仓大盘
                </button>
              </>
            )}
          </div>
        </div>

        {/* 分支诊断明细主卡片 */}
        <div className="code-card flex-col code-branch-health-table-card">
          <div className="flex-between code-branch-health-filter-bar">
            <div className="code-branch-health-section-heading">
              <h3 className="code-branch-health-section-title">分支诊断明细</h3>
              <span className="code-branch-health-section-count">
                共 {filteredBranches.length} 项
              </span>
            </div>

            <div className="code-branch-health-filter-controls">
              <div className="code-branch-health-search-wrap--inline">
                <Search size={14} className="code-branch-health-search-icon" />
                <input
                  type="text"
                  placeholder="检索分支名称或提交人..."
                  value={branchSearchQuery}
                  onChange={(e) => setBranchSearchQuery(e.target.value)}
                  disabled={!selectedRepo}
                  className="code-input code-branch-health-search-input"
                  aria-label="检索分支名称或提交人"
                />
                {branchSearchQuery && (
                  <button
                    type="button"
                    onClick={() => setBranchSearchQuery('')}
                    className="code-branch-health-search-clear"
                    aria-label="清空分支搜索"
                    title="清空搜索"
                  >
                    <X size={13} />
                  </button>
                )}
              </div>
            </div>
          </div>

          {/* KPI 状态筛选条 */}
          <div className="code-branch-health-kpi-bar" role="tablist" aria-label="分支状态筛选">
            {filterChips.map((chip, idx) => {
              const isActive = branchStatusFilter === chip.key
              const variantClass = chip.variant ? ` code-branch-health-kpi-chip--${chip.variant}` : ''
              const isZeroMuted = chip.key !== 'all' && chip.count === 0 && !isActive
              const showDot = Boolean(chip.variant) && chip.count > 0

              return (
                <React.Fragment key={chip.key}>
                  {idx === 1 && <span className="code-branch-health-kpi-divider" aria-hidden="true" />}
                  <button
                    type="button"
                    role="tab"
                    aria-selected={isActive}
                    disabled={!selectedRepo}
                    onClick={() => setBranchStatusFilter(chip.key)}
                    className={`code-branch-health-kpi-chip${variantClass}${isActive ? ' code-branch-health-kpi-chip--active' : ''}${isZeroMuted ? ' code-branch-health-kpi-chip--zero' : ''}`}
                  >
                    {showDot && (
                      <span
                        className={`code-branch-health-kpi-dot code-branch-health-kpi-dot--${chip.variant}`}
                        aria-hidden="true"
                      />
                    )}
                    <span>{chip.label}</span>
                    <span className="code-branch-health-kpi-count">{chip.count}</span>
                  </button>
                </React.Fragment>
              )
            })}
          </div>

          {/* 批量物理清理操作条 */}
          {isAdmin && selectedBranchNames.length > 0 && (
            <div className="code-branch-health-batch-bar">
              <div className="code-branch-health-batch-label">
                已勾选{' '}
                <span className="code-branch-health-batch-count">{selectedBranchNames.length}</span>{' '}
                个可清理分支
              </div>
              <div className="code-branch-health-batch-actions">
                <button
                  type="button"
                  disabled={isCleaning}
                  onClick={handleCleanupSelected}
                  className="btn btn-danger btn-small"
                >
                  <Trash2 size={13} /> 物理清理已选 ({selectedBranchNames.length})
                </button>
                <button
                  type="button"
                  disabled={isCleaning}
                  onClick={() => setSelectedBranchNames([])}
                  className="btn btn-secondary btn-small"
                >
                  清空选择
                </button>
              </div>
            </div>
          )}

          {/* 分支诊断表 */}
          <div className="code-branch-health-table-wrap">
            <table className="code-table code-branch-health-table">
              <thead>
                <tr>
                  {isAdmin && (
                    <th className="code-branch-health-col-check">
                      <input
                        type="checkbox"
                        checked={isAllSelectableChecked}
                        disabled={selectableBranchNames.length === 0}
                        onChange={(e) => handleToggleSelectAll(e.target.checked)}
                        aria-label="全选当前可清理分支"
                      />
                    </th>
                  )}
                  <th>分支名称</th>
                  <th>最后提交 Hash</th>
                  <th>最后提交时间</th>
                  <th>最后提交人</th>
                  <th>状态标记</th>
                </tr>
              </thead>
              <tbody>
                {!selectedRepo ? (
                  repos.length === 0 ? (
                    <EmptyState
                      inTable
                      colSpan={tableColCount}
                      type="folder"
                      title="暂无被管代码仓"
                      description="尚未引入分组或纳管代码仓，可先前往代码仓大盘引入根组并同步代码仓"
                      action={
                        <button
                          type="button"
                          onClick={handleGoToHub}
                          className="btn btn-primary btn-small"
                        >
                          <FolderGit2 size={13} /> 前往代码仓大盘
                        </button>
                      }
                    />
                  ) : isAllReposHealthy ? (
                    <EmptyState
                      inTable
                      colSpan={tableColCount}
                      type="success"
                      title="全仓分支状态健康"
                      description={`共监测 ${repos.length} 个被管代码仓，当前均无僵尸未合并或已合并待清理分支`}
                      action={
                        <button
                          type="button"
                          onClick={() => setOnlyStaleRepos(false)}
                          className="btn btn-secondary btn-small"
                        >
                          查看全部代码仓 ({repos.length})
                        </button>
                      }
                    />
                  ) : filteredRepos.length === 0 ? (
                    <EmptyState
                      inTable
                      colSpan={tableColCount}
                      type="search"
                      title="未找到匹配的代码仓"
                      description="当前搜索或筛选条件下没有符合要求的代码仓"
                      action={
                        <button
                          type="button"
                          onClick={handleResetRepoFilters}
                          className="btn btn-secondary btn-small"
                        >
                          <RotateCcw size={13} /> 清空代码仓筛选
                        </button>
                      }
                    />
                  ) : (
                    <EmptyState
                      inTable
                      colSpan={tableColCount}
                      type="data"
                      title="请在左侧选择代码仓"
                      description="在左侧代码仓列表中点击任意仓库即可查看分支健康诊断与清理详情"
                    />
                  )
                ) : loadingBranches ? (
                  <tr className="code-empty-state-table-row">
                    <td colSpan={tableColCount} className="code-empty-state-table-cell">
                      <div className="code-branch-health-loading">
                        <RefreshCw
                          className="animate-spin code-branch-health-icon--primary"
                          size={24}
                        />
                        <span>正在诊断仓库分支健康状态...</span>
                      </div>
                    </td>
                  </tr>
                ) : branches.length === 0 ? (
                  <EmptyState
                    inTable
                    colSpan={tableColCount}
                    type="success"
                    title="该仓库分支状态健康"
                    description="当前代码仓暂无已合并待清理或僵尸未合并分支"
                  />
                ) : filteredBranches.length === 0 ? (
                  <EmptyState
                    inTable
                    colSpan={tableColCount}
                    type="search"
                    title="未找到匹配的分支"
                    description="当前筛选或搜索条件下没有符合要求的分支，您可以调整或重置筛选条件"
                    action={
                      <button
                        type="button"
                        onClick={handleResetBranchFilters}
                        className="btn btn-secondary btn-small"
                      >
                        <RotateCcw size={13} /> 重置筛选条件
                      </button>
                    }
                  />
                ) : (
                  filteredBranches.map((b, index) => {
                    const isChecked = selectedBranchNames.includes(b.branch_name)
                    const normalizedStatus = normalizeBranchStatus(b.status)
                    const commitHash = b.last_commit_hash || b.last_commit_id || ''
                    const commitAuthor = b.last_author || b.last_commit_author || '-'

                    return (
                      <tr key={b.id ?? `${b.branch_name}-${index}`}>
                        {isAdmin && (
                          <td className="code-branch-health-td-check">
                            <input
                              type="checkbox"
                              checked={isChecked}
                              onChange={() => toggleSelectBranch(b.branch_name)}
                              disabled={!b.is_merged}
                              aria-label={`选择分支 ${b.branch_name}`}
                            />
                          </td>
                        )}
                        <td className="code-branch-health-branch-cell">
                          <div className="code-branch-health-branch-name">
                            <GitBranch size={14} className="code-branch-health-icon--primary" />
                            <ExternalRepoLink
                              href={deriveBranchWebUrl(
                                selectedRepo.http_url,
                                b.branch_name,
                                selectedRepo.ssh_url,
                              )}
                              label={b.branch_name}
                              variant="mono"
                              iconSize={12}
                            />
                          </div>
                        </td>
                        <td className="code-branch-health-hash-cell">
                          {commitHash ? commitHash.substring(0, 8) : '-'}
                        </td>
                        <td className="code-branch-health-time-cell">
                          {b.last_commit_time
                            ? new Date(b.last_commit_time).toLocaleString('zh-CN', { hour12: false })
                            : '-'}
                        </td>
                        <td className="code-branch-health-author-cell">
                          <div>{commitAuthor}</div>
                          {b.last_author_email && (
                            <div className="code-branch-health-subtext">{b.last_author_email}</div>
                          )}
                        </td>
                        <td>
                          {normalizedStatus === 'merged_stale' && (
                            <span className="code-badge code-badge--warning code-branch-health-status-badge">
                              <AlertTriangle size={12} /> 已合并待清理
                            </span>
                          )}
                          {normalizedStatus === 'unmerged_stale' && (
                            <span className="code-badge code-badge--danger code-branch-health-status-badge">
                              <AlertTriangle size={12} /> 僵尸未合并
                            </span>
                          )}
                          {normalizedStatus === 'active' && (
                            <span className="code-badge code-badge--success code-branch-health-status-badge">
                              <CheckCircle2 size={12} /> 活跃分支
                            </span>
                          )}
                        </td>
                      </tr>
                    )
                  })
                )}
              </tbody>
            </table>
          </div>
        </div>
      </div>
        </div>
      )}
    </div>
  )
}
