import React, { useState, useEffect } from 'react'
import { useNavigate } from 'react-router-dom'
import {
  BarChart3, GitBranch, Shield, AlertTriangle, CheckCircle2, RefreshCw,
  ArrowRight, Package, Webhook, FileText, TrendingDown
} from 'lucide-react'
import { ManagedDashboardStats } from '../types'
import { getManagedDashboardStats, triggerComplianceAudit } from '../api'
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
  const navigate = useNavigate()
  const [stats, setStats] = useState<ManagedDashboardStats | null>(null)
  const [loading, setLoading] = useState(false)
  const [auditing, setAuditing] = useState(false)

  const fetchStats = async () => {
    setLoading(true)
    try {
      const data = await getManagedDashboardStats({ apiBase, token })
      setStats(data)
    } catch (err) {
      console.error('获取 Dashboard 统计失败:', err)
    } finally {
      setLoading(false)
    }
  }

  const triggerAudit = async () => {
    setAuditing(true)
    try {
      await triggerComplianceAudit({ apiBase, token })
      await fetchStats()
    } catch (err) {
      console.error('合规巡检触发失败:', err)
    } finally {
      setAuditing(false)
    }
  }

  useEffect(() => { fetchStats() }, [])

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

      {/* KPI 卡片行 */}
      <div className="code-mdash-kpi-grid">
        <KpiCard icon={<Package size={18} />} label="纳管代码仓" value={`${stats.active_repos}`} sub={`总计 ${stats.total_repos} / 纳管率 ${managedRate}%`} tone="primary" />
        <KpiCard icon={<Shield size={18} />} label="合规率" value={`${stats.compliance_rate.toFixed(1)}%`} sub={`平均分 ${stats.compliance_avg_score.toFixed(0)} / 已巡检 ${stats.compliance_total_reports}`} tone="success" />
        <KpiCard icon={<GitBranch size={18} />} label="僵死分支" value={`${stats.total_stale_unmerged}`} sub={`已合并待清理 ${stats.total_stale_merged}`} tone="orange" />
        <KpiCard icon={<Webhook size={18} />} label="保护覆盖率" value={`${protectionRate}%`} sub={`Webhook ${webhookRate}%`} tone="info" />
        <KpiCard icon={<FileText size={18} />} label="待审批" value={`${stats.pending_approvals}`} sub={`有负责人 ${stats.repos_with_owner}/${stats.active_repos}`} tone="warning" onClick={() => navigate('/managed-repos/approvals')} />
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
                    <span className="code-mdash-stale-name">{item.repo_name}</span>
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
                <div
                  key={item.repo_id}
                  className="code-mdash-bottom-card"
                  onClick={() => navigate(`/managed-repos/hub?repo_id=${item.repo_id}`)}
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
                </div>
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
