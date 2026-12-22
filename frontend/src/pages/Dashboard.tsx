import React, { useState, useMemo } from 'react'
import { Loader2, RefreshCw, CheckCircle, XCircle, Terminal, Square, ExternalLink, ShieldCheck, Hammer, AlertTriangle, Search, Clock } from 'lucide-react'
import { EmptyState, resolveRepoWebUrl } from '@code/common'
import { ExternalRepoLink } from '../components/RepoExternalLink'
import { normalizeRepoWebUrl } from '../utils/repoLinks'
import { DashboardStats, ExecutionLog, CodeCheckDetails } from '../types'
import './Dashboard.css'

interface DashboardProps {
  stats: DashboardStats | null
  onViewExecDetails: (exec: ExecutionLog) => void
  onCancelExecution: (id: number) => void
  onRefresh: () => void
}

export const Dashboard: React.FC<DashboardProps> = ({
  stats,
  onViewExecDetails,
  onCancelExecution,
  onRefresh
}) => {
  const [taskTypeFilter, setTaskTypeFilter] = useState<'all' | 'build' | 'code_check'>('all')
  const [statusFilter, setStatusFilter] = useState<'all' | 'running' | 'success' | 'failed'>('all')
  const [searchQuery, setSearchQuery] = useState('')

  // Filtered runs calculation (Must be called before any early return)
  const filteredRuns = useMemo(() => {
    if (!stats || !stats.recent_runs) return []
    return stats.recent_runs.filter(run => {
      const isCodeCheck = run.task_type === 'code_check' || !!run.code_checker_task_id || !!run.code_check_details
      if (taskTypeFilter === 'build' && isCodeCheck) return false
      if (taskTypeFilter === 'code_check' && !isCodeCheck) return false

      if (statusFilter !== 'all') {
        if (statusFilter === 'running' && run.status !== 'running' && run.status !== 'pending') return false
        if (statusFilter === 'success' && run.status !== 'success') return false
        if (statusFilter === 'failed' && run.status !== 'failed') return false
      }

      if (searchQuery.trim()) {
        const q = searchQuery.toLowerCase().trim()
        const repoNameMatch = run.repo_name ? run.repo_name.toLowerCase().includes(q) : false
        const branchMatch = run.branch ? run.branch.toLowerCase().includes(q) : false
        const taskIdMatch = (run.task_id || run.id?.toString())?.toLowerCase().includes(q)
        const triggerUserMatch = run.trigger_user ? run.trigger_user.toLowerCase().includes(q) : false
        if (!repoNameMatch && !branchMatch && !taskIdMatch && !triggerUserMatch) return false
      }

      return true
    })
  }, [stats, taskTypeFilter, statusFilter, searchQuery])

  if (!stats) return null

  const formatTime = (isoString: string | null | undefined) => {
    if (!isoString) return '-'
    const date = new Date(isoString)
    return date.toLocaleString('zh-CN', { hour12: false })
  }

  const formatDuration = (seconds?: number) => {
    if (!seconds || seconds <= 0) return '-'
    if (seconds < 60) return `${seconds} 秒`
    const mins = Math.floor(seconds / 60)
    const secs = seconds % 60
    return `${mins} 分 ${secs} 秒`
  }

  const getRepoWebUrl = (url?: string) => {
    const webUrl = resolveRepoWebUrl(url)
    if (!webUrl) return null
    return webUrl.replace(/\.git$/i, '')
  }

  const parseCodeCheckDetails = (details?: CodeCheckDetails | string | null): CodeCheckDetails | null => {
    if (!details) return null
    if (typeof details === 'object') return details
    try {
      return JSON.parse(details) as CodeCheckDetails
    } catch {
      return null
    }
  }

  const gatePassPercentage = ((stats.gate_pass_rate ?? 1) * 100).toFixed(1)
  const successPercentage = (stats.success_rate * 100).toFixed(1)

  return (
    <div className="animate-fade-in code-page code-dashboard">
      <div className="code-page-header">
        <h2 className="code-dashboard-title">流水线控制中心</h2>
        <p className="code-dashboard-subtitle">
          实时观测 {stats.total_schemes ?? stats.total_repos} 个执行方案的持续集成与代码质量数据现状
        </p>
      </div>

      {/* Metrics cards grid */}
      <div className="code-dashboard-metrics">
        <div className="glass-card code-dashboard-metric-card">
          <span className="code-dashboard-metric-label">执行方案总数</span>
          <span className="code-dashboard-metric-value">{stats.total_schemes ?? stats.total_repos}</span>
          <span className="code-dashboard-metric-sub">全量配置执行方案</span>
        </div>
        <div className="glass-card code-dashboard-metric-card">
          <span className="code-dashboard-metric-label">活跃定时任务</span>
          <span className="code-dashboard-metric-value code-dashboard-metric-value--primary">{stats.active_schedulers}</span>
          <span className="code-dashboard-metric-sub">每日构建/定时计划</span>
        </div>
        <div className="glass-card code-dashboard-metric-card">
          <span className="code-dashboard-metric-label">流水线运行总数</span>
          <span className="code-dashboard-metric-value">{stats.total_runs}</span>
          <span className="code-dashboard-metric-sub">
            构建:{stats.build_count ?? 0} | 检查:{stats.code_check_count ?? 0}
          </span>
        </div>
        <div className="glass-card code-dashboard-metric-card">
          <span className="code-dashboard-metric-label">构建成功率</span>
          <span className="code-dashboard-metric-value code-dashboard-metric-value--success">
            {successPercentage}%
          </span>
          <span className="code-dashboard-metric-sub">失败次数: {stats.failed_runs ?? 0}</span>
        </div>
        <div className="glass-card code-dashboard-metric-card">
          <span className="code-dashboard-metric-label">门禁合规率</span>
          <span
            className={`code-dashboard-metric-value ${
              Number(gatePassPercentage) >= 80
                ? 'code-dashboard-metric-value--success'
                : 'code-dashboard-metric-value--warning'
            }`}
          >
            {gatePassPercentage}%
          </span>
          <span className="code-dashboard-metric-sub">代码质量门禁</span>
        </div>
        <div className="glass-card code-dashboard-metric-card">
          <span className="code-dashboard-metric-label">平均构建耗时</span>
          <span className="code-dashboard-metric-value code-dashboard-metric-value--duration">
            <Clock size={20} />
            {formatDuration(stats.avg_duration_sec)}
          </span>
          <span className="code-dashboard-metric-sub">任务平均运行时间</span>
        </div>
      </div>

      {/* Top Failed Repos Alert Card */}
      {stats.top_failed_repos && stats.top_failed_repos.length > 0 && stats.top_failed_repos.some(r => r.failed_count > 0) && (
        <div className="glass-card code-dashboard-alert-card">
          <div className="code-dashboard-alert-header">
            <AlertTriangle size={18} className="code-dashboard-alert-icon" />
            <h4 className="code-dashboard-alert-title">高风险仓告警（近期失败频次最高 Top 5）</h4>
          </div>
          <div className="code-dashboard-alert-list">
            {stats.top_failed_repos.filter(r => r.failed_count > 0).map((item, idx) => (
              <div key={idx} className="code-dashboard-alert-item">
                <ExternalRepoLink
                  href={normalizeRepoWebUrl(item.repo_url)}
                  label={item.repo_name}
                  className="code-dashboard-alert-repo"
                />
                <span className="code-dashboard-alert-count">
                  失败 {item.failed_count} 次
                </span>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Recent executions table */}
      <div className="glass-card code-page-main-card code-dashboard-table-card">
        <div className="code-page-toolbar code-dashboard-toolbar">
          <div className="code-dashboard-toolbar-title">
            <h3 className="code-dashboard-section-title">最近执行轨迹</h3>
            <span className="code-dashboard-record-count">
              (共 {filteredRuns.length} 条记录)
            </span>
          </div>

          <div className="code-dashboard-toolbar-controls">
            {/* Search Input */}
            <div className="code-dashboard-search">
              <Search size={14} className="code-dashboard-search-icon" />
              <input
                type="text"
                placeholder="搜索项目/分支/TaskID..."
                value={searchQuery}
                onChange={e => setSearchQuery(e.target.value)}
                className="code-dashboard-search-input"
              />
            </div>

            {/* Task Type Filter */}
            <div className="code-dashboard-filter-group">
              <button
                type="button"
                onClick={() => setTaskTypeFilter('all')}
                className={`code-dashboard-filter-btn ${taskTypeFilter === 'all' ? 'code-dashboard-filter-btn--active-all' : ''}`}
              >
                全部类型
              </button>
              <button
                type="button"
                onClick={() => setTaskTypeFilter('build')}
                className={`code-dashboard-filter-btn ${taskTypeFilter === 'build' ? 'code-dashboard-filter-btn--active-build' : ''}`}
              >
                构建
              </button>
              <button
                type="button"
                onClick={() => setTaskTypeFilter('code_check')}
                className={`code-dashboard-filter-btn ${taskTypeFilter === 'code_check' ? 'code-dashboard-filter-btn--active-check' : ''}`}
              >
                代码检查
              </button>
            </div>

            {/* Status Filter */}
            <div className="code-dashboard-filter-group">
              <button
                type="button"
                onClick={() => setStatusFilter('all')}
                className={`code-dashboard-filter-btn code-dashboard-filter-btn--compact ${statusFilter === 'all' ? 'code-dashboard-filter-btn--active-all' : ''}`}
              >
                全部状态
              </button>
              <button
                type="button"
                onClick={() => setStatusFilter('running')}
                className={`code-dashboard-filter-btn code-dashboard-filter-btn--compact ${statusFilter === 'running' ? 'code-dashboard-filter-btn--active-running' : ''}`}
              >
                运行中
              </button>
              <button
                type="button"
                onClick={() => setStatusFilter('success')}
                className={`code-dashboard-filter-btn code-dashboard-filter-btn--compact ${statusFilter === 'success' ? 'code-dashboard-filter-btn--active-success' : ''}`}
              >
                成功
              </button>
              <button
                type="button"
                onClick={() => setStatusFilter('failed')}
                className={`code-dashboard-filter-btn code-dashboard-filter-btn--compact ${statusFilter === 'failed' ? 'code-dashboard-filter-btn--active-failed' : ''}`}
              >
                失败
              </button>
            </div>

            <button className="btn btn-secondary btn-small" onClick={onRefresh}>
              <RefreshCw size={12} /> 刷新
            </button>
          </div>
        </div>

        <div className="code-table-wrap">
          <table className="code-dashboard-table">
            <thead>
              <tr>
                <th>任务类型</th>
                <th>代码仓</th>
                <th>分支</th>
                <th>触发源</th>
                <th>状态 / 门禁</th>
                <th>指标明细</th>
                <th>启动时间</th>
                <th className="code-dashboard-th--right">操作</th>
              </tr>
            </thead>
            <tbody>
              {filteredRuns && filteredRuns.length > 0 ? (
                filteredRuns.map((run) => {
                  const isCodeCheck = run.task_type === 'code_check' || !!run.code_checker_task_id || !!run.code_check_details
                  const ccDetails = parseCodeCheckDetails(run.code_check_details)
                  const reportURL = ccDetails?.checker_report_url || run.external_log_url
                  const isGatePassed = ccDetails?.gate_status && ['passed', 'success', 'ok', 'pass', 'true'].includes(ccDetails.gate_status.toLowerCase())
                  const repoWebUrl = getRepoWebUrl(run.repo_url)

                  return (
                    <tr key={run.id || run.task_id}>
                      <td>
                        <div className="code-dashboard-task-cell">
                          {isCodeCheck ? (
                            <span className="code-dashboard-type-tag code-dashboard-type-tag--check">
                              <ShieldCheck size={12} /> 代码检查
                            </span>
                          ) : (
                            <span className="code-dashboard-type-tag code-dashboard-type-tag--build">
                              <Hammer size={12} /> 构建
                            </span>
                          )}
                          <span className="code-dashboard-task-id">#{run.task_id || run.id}</span>
                        </div>
                      </td>
                      <td className="code-dashboard-td--repo">
                        {repoWebUrl ? (
                          <a
                            href={repoWebUrl}
                            target="_blank"
                            rel="noreferrer"
                            className="code-dashboard-repo-link"
                          >
                            {run.repo_name}
                            <ExternalLink size={11} className="code-dashboard-repo-link-icon" />
                          </a>
                        ) : (
                          <span>{run.repo_name}</span>
                        )}
                      </td>
                      <td>
                        <span className="code-dashboard-branch-pill">
                          {run.branch}
                        </span>
                      </td>
                      <td>
                        {run.trigger_type === 'manual' ? '手动' : run.trigger_type === 'mr' ? 'Merge Request' : run.trigger_type === 'schedule' ? '定时' : 'Webhook'}
                        {run.trigger_user ? <span className="code-dashboard-trigger-user">({run.trigger_user})</span> : null}
                      </td>
                      <td>
                        <div className="code-dashboard-status-cell">
                          <span className={`status-badge ${run.status}`}>
                            {run.status === 'running' && <Loader2 className="animate-spin" size={10} />}
                            {run.status === 'success' && <CheckCircle size={10} />}
                            {run.status === 'failed' && <XCircle size={10} />}
                            {run.status}
                          </span>
                          {isCodeCheck && ccDetails?.gate_status && (
                            <span
                              className={`code-dashboard-gate-badge ${
                                isGatePassed
                                  ? 'code-dashboard-gate-badge--passed'
                                  : 'code-dashboard-gate-badge--failed'
                              }`}
                            >
                              门禁: {ccDetails.gate_status.toUpperCase()}
                            </span>
                          )}
                        </div>
                      </td>
                      <td className="code-dashboard-td--metrics">
                        {isCodeCheck && ccDetails ? (
                          <div className="code-dashboard-metrics-detail">
                            <div>
                              缺陷: <strong className="code-dashboard-metrics-strong">{ccDetails.total_issues ?? 0}</strong>
                              {ccDetails.critical_issues ? <span className="code-dashboard-issue-critical">严重:{ccDetails.critical_issues}</span> : null}
                              {ccDetails.major_issues ? <span className="code-dashboard-issue-major">主要:{ccDetails.major_issues}</span> : null}
                            </div>
                            {ccDetails.code_duplication_rate ? (
                              <div className="code-dashboard-metrics-dup">
                                重复率: {ccDetails.code_duplication_rate}
                                {ccDetails.lines_scanned ? ` | ${ccDetails.lines_scanned} 行` : ''}
                              </div>
                            ) : null}
                          </div>
                        ) : (
                          <span className="code-dashboard-duration-muted">
                            {run.duration_sec ? `耗时 ${run.duration_sec} 秒` : '-'}
                          </span>
                        )}
                      </td>
                      <td className="code-dashboard-td--time">{formatTime(run.start_time)}</td>
                      <td className="code-dashboard-td--right">
                        <div className="code-dashboard-actions">
                          <button className="btn btn-secondary btn-small" onClick={() => onViewExecDetails(run)}>
                            <Terminal size={12} /> 日志
                          </button>
                          {reportURL ? (
                            <a
                              href={reportURL}
                              target="_blank"
                              rel="noreferrer"
                              className="btn btn-secondary btn-small code-dashboard-report-link"
                            >
                              <ExternalLink size={12} className="code-dashboard-report-icon" /> {isCodeCheck ? '扫描报告' : '三方日志'}
                            </a>
                          ) : null}
                          {(run.status === 'running' || run.status === 'pending') && (
                            <button className="btn btn-danger btn-small" onClick={() => onCancelExecution(run.id)}>
                              <Square size={12} /> 停止
                            </button>
                          )}
                        </div>
                      </td>
                    </tr>
                  )
                })
              ) : (
                <EmptyState
                  inTable
                  colSpan={8}
                  type="search"
                  title="暂无匹配的执行日志记录"
                  description="未发现符合当前检索条件的流水线执行记录。"
                />
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}
