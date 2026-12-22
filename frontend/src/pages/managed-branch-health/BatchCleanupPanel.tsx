import React, { useCallback, useEffect, useState } from 'react'
import { Drawer, useConfirm, useToast } from '@code/common'
import {
  AlertTriangle,
  Eye,
  Play,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  Trash2,
  XCircle,
} from 'lucide-react'
import type {
  BranchCleanupDryRunResult,
  BranchCleanupFilter,
  BranchCleanupItem,
  BranchCleanupJob,
  Department,
  ManagedGroup,
} from '../../types'
import {
  cancelBranchCleanupJob,
  createBranchCleanupJob,
  dryRunBranchCleanup,
  getBranchCleanupJob,
  getErrorMessage,
  getSystemOptions,
  listBranchCleanupJobs,
  listManagedGroups,
  restoreBranchCleanupItem,
  retryBranchCleanupJob,
} from '../../api'
import { formatDateTime } from '../../utils/governanceHelpers'
import { ExternalRepoLink, RepoAndGroupCell } from '../../components/RepoExternalLink'
import { deriveBranchWebUrl, normalizeRepoWebUrl } from '../../utils/repoLinks'

interface BatchCleanupPanelProps {
  apiBase: string
  token: string
}

const JOB_STATUS_LABELS: Record<string, { label: string; cls: string }> = {
  pending: { label: '排队中', cls: 'code-badge--muted' },
  running: { label: '清理中', cls: 'code-badge--info' },
  completed: { label: '已完成', cls: 'code-badge--success' },
  partial_failed: { label: '部分失败', cls: 'code-badge--warning' },
  failed: { label: '失败', cls: 'code-badge--danger' },
  cancelled: { label: '已取消', cls: 'code-badge--muted' },
}

const ITEM_STATUS_LABELS: Record<string, { label: string; cls: string }> = {
  pending: { label: '待执行', cls: 'code-badge--muted' },
  deleted: { label: '已物理删除', cls: 'code-badge--warning' },
  failed: { label: '删除失败', cls: 'code-badge--danger' },
  restored: { label: '已按快照恢复', cls: 'code-badge--success' },
  skipped: { label: '安全跳过', cls: 'code-badge--info' },
}

export const BatchCleanupPanel: React.FC<BatchCleanupPanelProps> = ({ apiBase, token }) => {
  const { showToast } = useToast()
  const confirmDialog = useConfirm()

  const [groups, setGroups] = useState<ManagedGroup[]>([])
  const [departments, setDepartments] = useState<Department[]>([])
  const [selectedGroupID, setSelectedGroupID] = useState<string>('')
  const [selectedDeptID, setSelectedDeptID] = useState<string>('')
  const [minStaleDays, setMinStaleDays] = useState<number>(90)

  const [dryRunResult, setDryRunResult] = useState<BranchCleanupDryRunResult | null>(null)
  const [dryRunning, setDryRunning] = useState(false)
  const [executing, setExecuting] = useState(false)

  const [jobs, setJobs] = useState<BranchCleanupJob[]>([])
  const [jobsLoading, setJobsLoading] = useState(false)

  const [drawerOpen, setDrawerOpen] = useState(false)
  const [detailLoading, setDetailLoading] = useState(false)
  const [detailJob, setDetailJob] = useState<BranchCleanupJob | null>(null)
  const [detailItems, setDetailItems] = useState<BranchCleanupItem[]>([])
  const [restoringItemId, setRestoringItemId] = useState<number | null>(null)

  useEffect(() => {
    Promise.all([listManagedGroups({ apiBase, token }), getSystemOptions({ apiBase, token })])
      .then(([grpList, opts]) => {
        setGroups(Array.isArray(grpList) ? grpList : [])
        setDepartments(Array.isArray(opts.departments) ? opts.departments : [])
      })
      .catch(() => {})
  }, [apiBase, token])

  const loadJobs = useCallback(async () => {
    setJobsLoading(true)
    try {
      const res = await listBranchCleanupJobs(1, 20, { apiBase, token })
      setJobs(Array.isArray(res.items) ? res.items : [])
    } catch (err) {
      showToast(getErrorMessage(err, '加载清理任务历史失败'), 'error')
    } finally {
      setJobsLoading(false)
    }
  }, [apiBase, token, showToast])

  useEffect(() => {
    void loadJobs()
  }, [loadJobs])

  useEffect(() => {
    const hasRunning = jobs.some((j) => j.status === 'pending' || j.status === 'running')
    if (!hasRunning) return
    const timer = setInterval(() => {
      void loadJobs()
    }, 4000)
    return () => clearInterval(timer)
  }, [jobs, loadJobs])

  const buildFilter = (): BranchCleanupFilter => ({
    managed_group_ids: selectedGroupID ? [Number(selectedGroupID)] : undefined,
    department_ids: selectedDeptID ? [Number(selectedDeptID)] : undefined,
    min_stale_days: minStaleDays >= 7 ? minStaleDays : 7,
  })

  const handleDryRun = async () => {
    setDryRunning(true)
    try {
      const res = await dryRunBranchCleanup(buildFilter(), { apiBase, token })
      setDryRunResult(res)
      showToast(
        `预演完成：命中 ${res.total_repos} 个仓库共 ${res.total_branches} 条已合并待清理分支`,
        'info',
      )
    } catch (err) {
      showToast(getErrorMessage(err, '预演清理清单失败'), 'error')
    } finally {
      setDryRunning(false)
    }
  }

  const handleExecuteCleanup = async () => {
    if (!dryRunResult || dryRunResult.total_branches === 0) {
      showToast('请先执行预演（Dry-Run）并确认存在候选分支', 'warning')
      return
    }
    const confirmed = await confirmDialog({
      title: '确认执行跨仓批量分支清理',
      content: `即将对 ${dryRunResult.total_repos} 个代码仓共计 ${dryRunResult.total_branches} 条已合并僵尸分支发起异步物理清理。所有分支均已记录 commit_hash 快照，可在历史明细中一键恢复。确认执行？`,
      type: 'danger',
      confirmText: '确认批量清理',
    })
    if (!confirmed) return

    setExecuting(true)
    try {
      const job = await createBranchCleanupJob(
        { ...buildFilter(), confirm_execute: true },
        { apiBase, token },
      )
      showToast(`批量清理任务 #${job.id} 已提交执行（共 ${job.total_branches} 条分支）`, 'success')
      setDryRunResult(null)
      await loadJobs()
    } catch (err) {
      showToast(getErrorMessage(err, '提交批量清理任务失败'), 'error')
    } finally {
      setExecuting(false)
    }
  }

  const handleOpenJobDetail = async (jobId: number) => {
    setDrawerOpen(true)
    setDetailLoading(true)
    try {
      const res = await getBranchCleanupJob(jobId, { apiBase, token })
      setDetailJob(res.job)
      setDetailItems(Array.isArray(res.items) ? res.items : [])
    } catch (err) {
      showToast(getErrorMessage(err, '加载清理任务明细失败'), 'error')
    } finally {
      setDetailLoading(false)
    }
  }

  const handleCancelJob = async (jobId: number) => {
    try {
      await cancelBranchCleanupJob(jobId, { apiBase, token })
      showToast(`已发送取消信号给任务 #${jobId}`, 'info')
      await loadJobs()
    } catch (err) {
      showToast(getErrorMessage(err, '取消任务失败'), 'error')
    }
  }

  const handleRetryJob = async (jobId: number) => {
    try {
      await retryBranchCleanupJob(jobId, { apiBase, token })
      showToast(`已触发任务 #${jobId} 失败项重试`, 'success')
      await loadJobs()
    } catch (err) {
      showToast(getErrorMessage(err, '重试失败'), 'error')
    }
  }

  const handleRestoreItem = async (item: BranchCleanupItem) => {
    const confirmed = await confirmDialog({
      title: '按快照恢复已清理分支',
      content: `将基于记录的 commit_hash (${item.commit_hash.slice(0, 8)}) 在仓库 ${item.repo_name} 中重新创建分支 ${item.branch_name}。确认恢复？`,
      confirmText: '确认恢复',
    })
    if (!confirmed) return

    setRestoringItemId(item.id)
    try {
      await restoreBranchCleanupItem(item.id, { apiBase, token })
      showToast(`已按快照恢复分支 ${item.branch_name}`, 'success')
      if (detailJob) {
        await handleOpenJobDetail(detailJob.id)
      }
    } catch (err) {
      showToast(getErrorMessage(err, '恢复分支失败'), 'error')
    } finally {
      setRestoringItemId(null)
    }
  }

  return (
    <div className="code-branch-health-panel-scroll">
      <div className="code-card code-branch-health-panel-card">
        <div className="code-branch-health-panel-header">
          <div>
            <h3 className="code-branch-health-section-title">R3 跨仓已合并分支批量清理编排</h3>
            <p className="code-branch-health-panel-desc">
              严格遵循 Fail-Closed 白名单规则：仅圈选「已合并且沉睡 ≥ N 天」分支，自动跳过受保护分支、默认主干与白名单前缀（master/main/develop/release/*/hotfix/*）；绝对不触碰未合并分支。
            </p>
          </div>
          <div className="code-branch-health-header-actions">
            <button
              type="button"
              onClick={handleDryRun}
              disabled={dryRunning}
              className="btn btn-secondary btn-small"
            >
              <Eye size={14} /> {dryRunning ? '预演圈选中...' : '预演清单 (Dry-Run)'}
            </button>
            <button
              type="button"
              onClick={handleExecuteCleanup}
              disabled={executing || !dryRunResult || dryRunResult.total_branches === 0}
              className="btn btn-danger btn-small"
            >
              <Trash2 size={14} /> {executing ? '提交中...' : '确认执行批量清理'}
            </button>
          </div>
        </div>

        <div className="code-branch-health-cleanup-filters">
          <select
            className="code-select"
            value={selectedGroupID}
            onChange={(e) => setSelectedGroupID(e.target.value)}
            aria-label="筛选代码组"
          >
            <option value="">全部被管代码组</option>
            {groups.map((g) => (
              <option key={g.id} value={String(g.id)}>
                {g.full_path || g.name}
              </option>
            ))}
          </select>

          <select
            className="code-select"
            value={selectedDeptID}
            onChange={(e) => setSelectedDeptID(e.target.value)}
            aria-label="筛选部门"
          >
            <option value="">全部部门</option>
            {departments.map((d) => (
              <option key={d.id} value={String(d.id)}>
                {d.name}
              </option>
            ))}
          </select>

          <label className="code-branch-health-inline-label">
            <span>最少沉睡天数 (≥7):</span>
            <input
              type="number"
              min={7}
              max={3650}
              value={minStaleDays}
              onChange={(e) => setMinStaleDays(Math.max(7, Number(e.target.value) || 7))}
              className="code-input code-branch-health-days-input"
            />
          </label>
        </div>

        {dryRunResult && (
          <div className="code-branch-health-dryrun-box">
            <div className="code-branch-health-dryrun-summary">
              <span className="code-badge code-badge--danger">
                命中可清理分支：{dryRunResult.total_branches} 条（覆盖 {dryRunResult.total_repos} 仓）
              </span>
              <span className="code-badge code-badge--muted">
                <ShieldAlert size={12} /> 跳过受保护：{dryRunResult.excluded_protected_count}
              </span>
              <span className="code-badge code-badge--muted">
                跳过白名单/主干：{dryRunResult.excluded_whitelist_count}
              </span>
              <span className="code-badge code-badge--muted">
                跳过近期活跃：{dryRunResult.excluded_recent_count}
              </span>
            </div>

            {dryRunResult.candidates.length > 0 ? (
              <div className="code-branch-health-table-wrap" style={{ maxHeight: 280 }}>
                <table className="code-table code-branch-health-table">
                  <thead>
                    <tr>
                      <th>仓库名 / 组路径</th>
                      <th>待清理分支</th>
                      <th>Commit Hash</th>
                      <th>最后作者 / 邮箱</th>
                      <th>沉睡天数</th>
                    </tr>
                  </thead>
                  <tbody>
                    {dryRunResult.candidates.slice(0, 100).map((c) => (
                      <tr key={`${c.managed_repository_id}-${c.branch_name}`}>
                        <td>
                          <RepoAndGroupCell
                            repoName={c.repo_name}
                            groupPath={c.group_path}
                            httpUrl={c.repo_url}
                          />
                        </td>
                        <td>
                          <ExternalRepoLink
                            href={deriveBranchWebUrl(c.repo_url, c.branch_name)}
                            label={c.branch_name}
                            variant="mono"
                            iconSize={11}
                          />
                        </td>
                        <td className="code-branch-health-hash-cell">{c.commit_hash.slice(0, 8)}</td>
                        <td>
                          {c.last_author || '-'}
                          {c.last_author_email && (
                            <span className="code-branch-health-subtext">{c.last_author_email}</span>
                          )}
                        </td>
                        <td>{c.stale_days} 天</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : (
              <div className="code-branch-health-subtext">当前筛选范围内无可清理的已合并僵死分支。</div>
            )}
          </div>
        )}
      </div>

      <div className="code-card code-branch-health-panel-card">
        <div className="code-branch-health-panel-header">
          <h3 className="code-branch-health-section-title">批量清理任务执行台账</h3>
          <button
            type="button"
            onClick={loadJobs}
            disabled={jobsLoading}
            className="btn btn-secondary btn-small"
          >
            <RefreshCw size={14} className={jobsLoading ? 'animate-spin' : ''} /> 刷新任务列表
          </button>
        </div>

        <div className="code-branch-health-table-wrap">
          <table className="code-table code-branch-health-table">
            <thead>
              <tr>
                <th>任务 ID</th>
                <th>发起人</th>
                <th>状态</th>
                <th>执行进度（成功 / 失败 / 总数）</th>
                <th>创建时间</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              {jobs.length === 0 ? (
                <tr>
                  <td colSpan={6} style={{ textAlign: 'center', padding: 32 }}>
                    {jobsLoading ? '正在加载清理任务历史...' : '暂无跨仓批量清理任务记录'}
                  </td>
                </tr>
              ) : (
                jobs.map((job) => {
                  const st = JOB_STATUS_LABELS[job.status] || {
                    label: job.status,
                    cls: 'code-badge--muted',
                  }
                  const canCancel = job.status === 'pending' || job.status === 'running'
                  const canRetry =
                    (job.status === 'partial_failed' || job.status === 'failed') &&
                    job.fail_count > 0
                  return (
                    <tr key={job.id}>
                      <td>#{job.id}</td>
                      <td>{job.operator_name || `User#${job.operator_id}`}</td>
                      <td>
                        <span className={`code-badge ${st.cls}`}>{st.label}</span>
                      </td>
                      <td>
                        {job.success_count} 成功 / {job.fail_count} 失败 / {job.total_branches} 总计（完成 {job.completed_branches}）
                      </td>
                      <td>{formatDateTime(job.created_at)}</td>
                      <td>
                        <div className="code-branch-health-header-actions">
                          <button
                            type="button"
                            onClick={() => handleOpenJobDetail(job.id)}
                            className="btn btn-secondary btn-small"
                          >
                            <Eye size={13} /> 明细与恢复
                          </button>
                          {canCancel && (
                            <button
                              type="button"
                              onClick={() => handleCancelJob(job.id)}
                              className="btn btn-danger btn-small"
                            >
                              <XCircle size={13} /> 取消
                            </button>
                          )}
                          {canRetry && (
                            <button
                              type="button"
                              onClick={() => handleRetryJob(job.id)}
                              className="btn btn-primary btn-small"
                            >
                              <Play size={13} /> 重试失败项
                            </button>
                          )}
                        </div>
                      </td>
                    </tr>
                  )
                })
              )}
            </tbody>
          </table>
        </div>
      </div>

      <Drawer
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        title={detailJob ? `清理任务 #${detailJob.id} — 逐分支快照与恢复` : '清理明细'}
        width="820px"
      >
        {detailLoading ? (
          <p>正在加载任务明细...</p>
        ) : detailItems.length === 0 ? (
          <p>该任务暂无分支明细记录。</p>
        ) : (
          <div className="code-branch-health-table-wrap">
            <table className="code-table code-branch-health-table">
              <thead>
                <tr>
                  <th>代码仓</th>
                  <th>分支名</th>
                  <th>Commit Hash</th>
                  <th>状态</th>
                  <th>说明 / 错误</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {detailItems.map((item) => {
                  const st = ITEM_STATUS_LABELS[item.status] || {
                    label: item.status,
                    cls: 'code-badge--muted',
                  }
                  return (
                    <tr key={item.id}>
                      <td>
                        <ExternalRepoLink
                          href={normalizeRepoWebUrl(item.repo_url)}
                          label={item.repo_name}
                          variant="primary"
                          iconSize={12}
                        />
                      </td>
                      <td>
                        <ExternalRepoLink
                          href={deriveBranchWebUrl(item.repo_url, item.branch_name)}
                          label={item.branch_name}
                          variant="mono"
                          iconSize={11}
                        />
                      </td>
                      <td className="code-branch-health-hash-cell">
                        {item.commit_hash ? item.commit_hash.slice(0, 8) : '-'}
                      </td>
                      <td>
                        <span className={`code-badge ${st.cls}`}>{st.label}</span>
                      </td>
                      <td>
                        {item.error_message ? (
                          <span className="code-branch-health-subtext">
                            <AlertTriangle size={12} /> {item.error_message}
                          </span>
                        ) : item.restored_at ? (
                          `恢复于 ${formatDateTime(item.restored_at)}`
                        ) : (
                          '-'
                        )}
                      </td>
                      <td>
                        {item.status === 'deleted' && item.commit_hash && (
                          <button
                            type="button"
                            onClick={() => handleRestoreItem(item)}
                            disabled={restoringItemId === item.id}
                            className="btn btn-primary btn-small"
                          >
                            <RotateCcw size={13} />{' '}
                            {restoringItemId === item.id ? '恢复中...' : '按快照恢复'}
                          </button>
                        )}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </Drawer>
    </div>
  )
}
