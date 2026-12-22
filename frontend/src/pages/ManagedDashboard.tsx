import React, { useState, useEffect, useRef, useCallback } from 'react'
import {
  BarChart3, GitBranch, Shield, AlertTriangle, CheckCircle2, RefreshCw,
  ArrowRight, Package, Webhook, FileText, TrendingDown, X, XCircle
} from 'lucide-react'
import { ComplianceAuditJob, ManagedDashboardStats } from '../types'
import {
  cancelComplianceAuditJob,
  getActiveComplianceAuditJob,
  getComplianceAuditJob,
  getManagedDashboardStats,
  triggerComplianceAudit,
} from '../api'
import { computeAuditJobProgress } from '../utils/complianceHelpers'
import { PipelineLink, usePipelineNavigate } from '../utils/routing'
import { ExternalRepoLink } from '../components/RepoExternalLink'
import { normalizeRepoWebUrl } from '../utils/repoLinks'
import './ManagedDashboard.css'

interface ManagedDashboardProps {
  apiBase: string
  token: string
  isAdmin?: boolean
}

type KpiTone = 'primary' | 'success' | 'orange' | 'info' | 'warning'

const getGradeModifier = (grade: string): string => {
  switch (grade) {
    case 'A':
      return 'a'
    case 'B':
      return 'b'
    case 'C':
      return 'c'
    case 'D':
      return 'd'
    default:
      return 'unknown'
  }
}

export const ManagedDashboard: React.FC<ManagedDashboardProps> = ({ apiBase, token, isAdmin }) => {
  const { navigateModule } = usePipelineNavigate()
  const [stats, setStats] = useState<ManagedDashboardStats | null>(null)
  const [loading, setLoading] = useState(false)
  const [auditing, setAuditing] = useState(false)
  const [cancelling, setCancelling] = useState(false)
  const [auditJob, setAuditJob] = useState<ComplianceAuditJob | null>(null)
  const pollTimerRef = useRef<number | null>(null)

  const stopPolling = useCallback(() => {
    if (pollTimerRef.current !== null) {
      window.clearInterval(pollTimerRef.current)
      pollTimerRef.current = null
    }
  }, [])

  const fetchStats = useCallback(async () => {
    setLoading(true)
    try {
      const data = await getManagedDashboardStats({ apiBase, token })
      setStats(data)
    } catch (err) {
      console.error('获取 Dashboard 统计失败:', err)
    } finally {
      setLoading(false)
    }
  }, [apiBase, token])

  const startJobPolling = useCallback(
    (jobId: number) => {
      stopPolling()
      const pollOnce = async () => {
        try {
          const job = await getComplianceAuditJob(jobId, { apiBase, token })
          setAuditJob(job)
          const prog = computeAuditJobProgress(job)
          if (prog.isTerminal) {
            stopPolling()
            setAuditing(false)
            await fetchStats()
          }
        } catch (err) {
          console.error('轮询合规巡检任务失败:', err)
          stopPolling()
          setAuditing(false)
        }
      }
      pollTimerRef.current = window.setInterval(() => {
        void pollOnce()
      }, 1500)
    },
    [apiBase, token, fetchStats, stopPolling],
  )

  const triggerAudit = async () => {
    setAuditing(true)
    try {
      const res = await triggerComplianceAudit({ apiBase, token })
      const initialJob: ComplianceAuditJob = res.job || {
        id: res.job_id,
        trigger_type: 'manual',
        triggered_by: 0,
        status: 'pending',
        total_repos: 0,
        completed_repos: 0,
        success_count: 0,
        fail_count: 0,
        created_at: new Date().toISOString(),
        updated_at: new Date().toISOString(),
      }
      setAuditJob(initialJob)
      if (computeAuditJobProgress(initialJob).isTerminal) {
        setAuditing(false)
        await fetchStats()
      } else {
        startJobPolling(res.job_id)
      }
    } catch (err) {
      console.error('合规巡检触发失败:', err)
      setAuditing(false)
    }
  }

  const handleCancelAudit = async () => {
    if (!auditJob || cancelling) return
    setCancelling(true)
    try {
      const res = await cancelComplianceAuditJob(auditJob.id, { apiBase, token })
      stopPolling()
      setAuditJob(res.job)
      setAuditing(false)
      await fetchStats()
    } catch (err) {
      console.error('取消合规巡检任务失败:', err)
      try {
        const latest = await getComplianceAuditJob(auditJob.id, { apiBase, token })
        setAuditJob(latest)
        if (computeAuditJobProgress(latest).isTerminal) {
          stopPolling()
          setAuditing(false)
          await fetchStats()
        }
      } catch {
        // ignore secondary sync failure
      }
    } finally {
      setCancelling(false)
    }
  }

  useEffect(() => {
    void fetchStats()
    let cancelled = false
    if (isAdmin) {
      void (async () => {
        try {
          const res = await getActiveComplianceAuditJob({ apiBase, token })
          if (cancelled || !res.job) return
          setAuditJob(res.job)
          if (!computeAuditJobProgress(res.job).isTerminal) {
            setAuditing(true)
            startJobPolling(res.job.id)
          }
        } catch (err) {
          console.error('查询进行中合规巡检任务失败:', err)
        }
      })()
    }
    return () => {
      cancelled = true
      stopPolling()
    }
  }, [apiBase, token, isAdmin, fetchStats, startJobPolling, stopPolling])

  if (loading && !stats) {
    return (
      <div className="code-mdash-loading">
        <RefreshCw size={20} className="animate-spin code-mdash-loading-icon" />
        加载中...
      </div>
    )
  }

  if (!stats) return null

  const managedRate = stats.total_repos > 0 ? ((stats.active_repos / stats.total_repos) * 100).toFixed(1) : '0'
  const protectionRate = stats.active_repos > 0 ? ((stats.repos_with_protection / stats.active_repos) * 100).toFixed(1) : '0'
  const webhookRate = stats.active_repos > 0 ? ((stats.webhook_registered / stats.active_repos) * 100).toFixed(1) : '0'

  const gradeTotal = stats.compliance_grade_a + stats.compliance_grade_b + stats.compliance_grade_c + stats.compliance_grade_d

  return (
    <div className="animate-fade-in code-page code-mdash-page">
      {/* 页头 */}
      <div className="code-page-header code-mdash-header">
        <div>
          <h2 className="code-mdash-title">
            <BarChart3 size={24} className="code-mdash-icon--primary" />
            管控 Dashboard
          </h2>
          <p className="code-mdash-subtitle">
            代码仓资产全景、合规度量与风险预警
          </p>
        </div>
        <div className="code-mdash-actions">
          <button
            onClick={fetchStats}
            disabled={loading}
            className="btn btn-secondary btn-small"
          >
            <RefreshCw size={14} className={loading ? 'animate-spin' : ''} />
            刷新
          </button>
          {isAdmin && (
            <button
              onClick={triggerAudit}
              disabled={auditing}
              className="btn btn-primary btn-small"
            >
              <Shield size={14} />
              {auditing ? '巡检中...' : '立即合规巡检'}
            </button>
          )}
        </div>
      </div>

      {/* 异步合规巡检任务进度条 */}
      {auditJob && (() => {
        const progress = computeAuditJobProgress(auditJob)
        const statusTextMap: Record<ComplianceAuditJob['status'], string> = {
          pending: '排队中',
          running: '巡检进行中',
          completed: '巡检已完成',
          failed: '巡检失败',
          cancelled: '巡检已取消',
        }
        return (
          <div className="glass-card code-mdash-job-card">
            <div className="code-mdash-job-header">
              <div className="code-mdash-job-title">
                <Shield size={15} className="code-mdash-icon--primary" />
                <span>
                  全量合规巡检任务 #{auditJob.id} · {statusTextMap[auditJob.status]}
                </span>
              </div>
              <div className="code-mdash-job-meta">
                <span>
                  进度：{auditJob.completed_repos} / {auditJob.total_repos} 仓 ({progress.percent}%)
                </span>
                <span className="code-mdash-job-success">成功 {auditJob.success_count}</span>
                {auditJob.fail_count > 0 && (
                  <span className="code-mdash-job-fail">失败 {auditJob.fail_count}</span>
                )}
                {!progress.isTerminal && isAdmin && (
                  <button
                    type="button"
                    onClick={handleCancelAudit}
                    disabled={cancelling}
                    className="btn btn-danger btn-small"
                    title="取消当前全量合规巡检任务"
                  >
                    <XCircle size={12} />
                    {cancelling ? '取消中...' : '取消巡检'}
                  </button>
                )}
                {progress.isTerminal && (
                  <button
                    type="button"
                    onClick={() => setAuditJob(null)}
                    className="btn btn-secondary btn-small"
                    title="关闭进度条"
                  >
                    <X size={12} />
                  </button>
                )}
              </div>
            </div>
            <div className="code-mdash-job-bar">
              <div
                className={`code-mdash-job-fill code-mdash-job-fill--${auditJob.status === 'failed' ? 'danger' : auditJob.status === 'completed' ? 'success' : auditJob.status === 'cancelled' ? 'muted' : 'primary'}`}
                style={{ width: `${progress.percent}%` }}
              />
            </div>
            {auditJob.error_message && (auditJob.status === 'cancelled' || auditJob.status === 'failed') && (
              <div className="code-mdash-job-reason">{auditJob.error_message}</div>
            )}
          </div>
        )
      })()}

      {/* KPI 卡片行 */}
      <div className="code-mdash-kpi-grid">
        <KpiCard icon={<Package size={18} />} label="纳管代码仓" value={`${stats.active_repos}`} sub={`总计 ${stats.total_repos} / 纳管率 ${managedRate}%`} tone="primary" />
        <KpiCard icon={<Shield size={18} />} label="合规率" value={`${stats.compliance_rate.toFixed(1)}%`} sub={`平均分 ${stats.compliance_avg_score.toFixed(0)} / 已巡检 ${stats.compliance_total_reports}`} tone="success" />
        <KpiCard icon={<GitBranch size={18} />} label="僵死分支" value={`${stats.total_stale_unmerged}`} sub={`已合并待清理 ${stats.total_stale_merged}`} tone="orange" />
        <KpiCard icon={<Webhook size={18} />} label="保护覆盖率" value={`${protectionRate}%`} sub={`Webhook ${webhookRate}%`} tone="info" />
        <KpiCard icon={<FileText size={18} />} label="待审批" value={`${stats.pending_approvals}`} sub={`有负责人 ${stats.repos_with_owner}/${stats.active_repos}`} tone="warning" onClick={() => navigateModule('/managed-repos/approvals')} />
      </div>

      {/* 中部：合规等级分布 + 排行榜 */}
      <div className="code-mdash-mid-grid">
        {/* 合规等级分布 */}
        <div className="glass-card">
          <h3 className="code-mdash-section-title">
            <Shield size={16} className="code-mdash-icon--primary" />
            合规等级分布
          </h3>
          {gradeTotal > 0 ? (
            <div>
              {/* 条形图 */}
              <div className="code-mdash-grade-bar">
                {(['A', 'B', 'C', 'D'] as const).map(g => {
                  const count = stats[`compliance_grade_${g.toLowerCase()}` as keyof ManagedDashboardStats] as number
                  const pct = gradeTotal > 0 ? (count / gradeTotal) * 100 : 0
                  if (pct === 0) return null
                  return (
                    <div
                      key={g}
                      className={`code-mdash-grade-segment code-mdash-grade-segment--${g.toLowerCase()}${pct <= 3 ? ' code-mdash-grade-segment--narrow' : ''}`}
                      style={{ width: `${pct}%` }}
                    >
                      {pct > 8 ? `${g} ${count}` : ''}
                    </div>
                  )
                })}
              </div>
              {/* 图例 */}
              <div className="code-mdash-grade-legend">
                {(['A', 'B', 'C', 'D'] as const).map(g => {
                  const count = stats[`compliance_grade_${g.toLowerCase()}` as keyof ManagedDashboardStats] as number
                  return (
                    <div key={g} className="code-mdash-grade-legend-item">
                      <span className={`code-mdash-grade-dot code-mdash-grade-dot--${g.toLowerCase()}`} />
                      {g} 级: <strong className="code-mdash-grade-count">{count}</strong> 个 ({gradeTotal > 0 ? ((count / gradeTotal) * 100).toFixed(0) : 0}%)
                    </div>
                  )
                })}
              </div>
            </div>
          ) : (
            <div className="code-mdash-empty">
              暂无合规巡检数据，请先执行巡检
            </div>
          )}
        </div>

        {/* 僵死分支 Top5 */}
        <div className="glass-card">
          <h3 className="code-mdash-section-title">
            <AlertTriangle size={16} className="code-mdash-icon--orange" />
            僵死分支 Top5
          </h3>
          {stats.stale_top5 && stats.stale_top5.length > 0 ? (
            <div className="code-mdash-stale-list">
              {stats.stale_top5.map((item, i) => (
                <div key={item.repo_id} className="code-mdash-stale-item">
                  <div className="code-mdash-stale-left">
                    <span className={`code-mdash-rank code-mdash-rank--${i < 3 ? i + 1 : 'other'}`}>{i + 1}</span>
                    <ExternalRepoLink
                      href={normalizeRepoWebUrl(item.http_url, item.ssh_url)}
                      label={item.repo_name}
                      className="code-mdash-stale-name"
                    />
                  </div>
                  <span className="code-mdash-stale-count">{item.stale_unmerged_count} 个分支</span>
                </div>
              ))}
            </div>
          ) : (
            <div className="code-mdash-empty">
              <CheckCircle2 size={20} className="code-mdash-empty-icon code-mdash-icon--success" /><br />所有仓库分支状况良好
            </div>
          )}
        </div>
      </div>

      {/* 底部：合规评分最低仓库 */}
      <div className="glass-card code-page-main-card code-mdash-bottom-section">
        <h3 className="code-mdash-section-title">
          <TrendingDown size={16} className="code-mdash-icon--danger" />
          合规评分最低仓库 Top5
        </h3>
        {stats.compliance_bottom5 && stats.compliance_bottom5.length > 0 ? (
          <div className="code-mdash-bottom-grid">
            {stats.compliance_bottom5.map(item => {
              const gradeMod = getGradeModifier(item.grade)
              return (
                <PipelineLink
                  key={item.repo_id}
                  to={`/managed-repos/hub?repo_id=${item.repo_id}&tab=compliance`}
                  className="code-mdash-bottom-card"
                >
                  <div className="code-mdash-bottom-left">
                    <span className={`code-mdash-grade-badge code-mdash-grade-badge--${gradeMod}`}>{item.grade}</span>
                    <span className="code-mdash-bottom-name">
                      {item.repo_name}
                    </span>
                  </div>
                  <div className="code-mdash-bottom-right">
                    <span className={`code-mdash-bottom-score code-mdash-bottom-score--${gradeMod}`}>{item.score}分</span>
                    <ArrowRight size={14} className="code-mdash-bottom-arrow" />
                  </div>
                </PipelineLink>
              )
            })}
          </div>
        ) : (
          <div className="code-mdash-empty">
            暂无合规巡检数据
          </div>
        )}
      </div>
    </div>
  )
}

// KPI 卡片组件
const KpiCard: React.FC<{
  icon: React.ReactNode
  label: string
  value: string
  sub: string
  tone: KpiTone
  onClick?: () => void
}> = ({ icon, label, value, sub, tone, onClick }) => (
  <div
    className={`glass-card code-mdash-kpi-card code-mdash-kpi-card--${tone}${onClick ? ' code-mdash-kpi-card--clickable' : ''}`}
    onClick={onClick}
  >
    <div className="code-mdash-kpi-label">
      <span className={`code-mdash-kpi-icon code-mdash-kpi-icon--${tone}`}>{icon}</span>
      {label}
    </div>
    <div className="code-mdash-kpi-value">{value}</div>
    <div className="code-mdash-kpi-sub">{sub}</div>
  </div>
)
