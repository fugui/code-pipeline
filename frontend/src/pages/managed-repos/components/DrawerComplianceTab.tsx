import React, { useState } from 'react'
import { Modal, useConfirm } from '@code/common'
import {
  AlertTriangle,
  CalendarClock,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Edit3,
  GitBranch,
  History,
  HelpCircle,
  Plus,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Trash2,
  XCircle,
} from 'lucide-react'
import type {
  ComplianceCheckStatus,
  ComplianceExemption,
  ComplianceRemediationLog,
  RepoComplianceReport,
} from '../../../types'
import {
  canRollbackRemediationLog,
  getComplianceGradeTone,
  groupChecksByDimension,
  normalizeCheckStatus,
  summarizeComplianceReport,
} from '../../../utils/complianceHelpers'
import {
  computeExemptionDaysLeft,
  formatShortDate,
  isExemptionExpiringSoon,
} from '../../../utils/governanceHelpers'
import type { ManagedDrawerTab } from '../../../utils/managedRepoLinkage'
import type { ManagedRepository } from '../types'
import './DrawerComplianceTab.css'

export interface DrawerComplianceTabProps {
  activeRepo: ManagedRepository
  report: RepoComplianceReport | null
  history: RepoComplianceReport[]
  remediationLogs: ComplianceRemediationLog[]
  exemptions: ComplianceExemption[]
  isLoading: boolean
  isAuditing: boolean
  rollingBackLogId: number | null
  isAdmin: boolean
  canOperate: boolean
  oauthEnabled?: boolean
  onTriggerComplianceAudit: (repoId: number) => void
  onOpenRemediationModal: (repoId: number) => void
  onRollbackRemediation: (repoId: number, log: ComplianceRemediationLog) => void
  onCreateExemption: (repoId: number, payload: { check_key: string; reason: string; expires_at: string }) => Promise<void>
  onRenewExemption: (repoId: number, exemptionId: number, payload: { expires_at: string; reason: string }) => Promise<void>
  onRevokeExemption: (repoId: number, exemptionId: number) => Promise<void>
  onOpenEditDrawer: (repo: ManagedRepository) => void
  onSwitchTab: (tab: ManagedDrawerTab) => void
}

function defaultRenewDate(currentExpiresAt?: string): string {
  const baseMs = Math.max(Date.now(), currentExpiresAt ? Date.parse(currentExpiresAt) || 0 : 0)
  const target = new Date(baseMs + 30 * 24 * 60 * 60 * 1000)
  return target.toISOString().slice(0, 10)
}

const METADATA_GUIDED_KEYS = new Set([
  'has_description',
  'has_language',
  'has_owner',
  'has_department',
  'has_subsystem',
])

const BRANCH_HYGIENE_GUIDED_KEYS = new Set([
  'stale_unmerged_limit',
  'stale_merged_limit',
])

const STATUS_META: Record<
  ComplianceCheckStatus,
  { text: string; badgeClass: string; icon: React.ReactNode }
> = {
  passed: {
    text: '通过',
    badgeClass: 'code-badge code-badge--success',
    icon: <CheckCircle2 size={12} />,
  },
  failed: {
    text: '未通过',
    badgeClass: 'code-badge code-badge--danger',
    icon: <XCircle size={12} />,
  },
  unknown: {
    text: '采集异常',
    badgeClass: 'code-badge code-badge--warning',
    icon: <HelpCircle size={12} />,
  },
  exempted: {
    text: '已豁免',
    badgeClass: 'code-badge code-badge--info',
    icon: <ShieldCheck size={12} />,
  },
}

const SEVERITY_LABEL: Record<string, { text: string; cls: string }> = {
  critical: { text: '红线', cls: 'code-badge code-badge--danger' },
  important: { text: '重要', cls: 'code-badge code-badge--warning' },
  suggestion: { text: '建议', cls: 'code-badge code-badge--muted' },
}

const ACTION_LABEL: Record<ComplianceRemediationLog['action_type'], string> = {
  apply: '一键合格',
  rollback: '快照回滚',
  init_on_create: '建仓初始化',
}

const LOG_STATUS_META: Record<
  ComplianceRemediationLog['status'],
  { text: string; cls: string }
> = {
  running: { text: '执行中', cls: 'code-badge code-badge--info' },
  success: { text: '全部成功', cls: 'code-badge code-badge--success' },
  partial_failed: { text: '部分失败', cls: 'code-badge code-badge--warning' },
  failed: { text: '执行失败', cls: 'code-badge code-badge--danger' },
}

export const DrawerComplianceTab: React.FC<DrawerComplianceTabProps> = ({
  activeRepo,
  report,
  history,
  remediationLogs,
  exemptions,
  isLoading,
  isAuditing,
  rollingBackLogId,
  isAdmin,
  canOperate,
  oauthEnabled = false,
  onTriggerComplianceAudit,
  onOpenRemediationModal,
  onRollbackRemediation,
  onCreateExemption,
  onRenewExemption,
  onRevokeExemption,
  onOpenEditDrawer,
  onSwitchTab,
}) => {
  const confirmDialog = useConfirm()
  const [logsExpanded, setLogsExpanded] = useState(false)
  const [renewTarget, setRenewTarget] = useState<ComplianceExemption | null>(null)
  const [renewExpiresAt, setRenewExpiresAt] = useState('')
  const [renewReason, setRenewReason] = useState('')
  const [renewSubmitting, setRenewSubmitting] = useState(false)

  const [createExOpen, setCreateExOpen] = useState(false)
  const [createExKey, setCreateExKey] = useState('')
  const [createExExpiresAt, setCreateExExpiresAt] = useState(() => defaultRenewDate())
  const [createExReason, setCreateExReason] = useState('')
  const [createExSubmitting, setCreateExSubmitting] = useState(false)

  const openRenewModal = (ex: ComplianceExemption) => {
    setRenewTarget(ex)
    setRenewExpiresAt(defaultRenewDate(ex.expires_at))
    setRenewReason('经审批延续临时合规豁免')
  }

  const handleRenewSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!renewTarget || !renewExpiresAt) return
    setRenewSubmitting(true)
    try {
      await onRenewExemption(activeRepo.id, renewTarget.id, {
        expires_at: renewExpiresAt,
        reason: renewReason.trim(),
      })
      setRenewTarget(null)
    } catch {
      // toast 由外层处理
    } finally {
      setRenewSubmitting(false)
    }
  }

  const handleCreateExSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!createExKey.trim() || !createExExpiresAt || !createExReason.trim()) return
    setCreateExSubmitting(true)
    try {
      await onCreateExemption(activeRepo.id, {
        check_key: createExKey.trim(),
        expires_at: createExExpiresAt,
        reason: createExReason.trim(),
      })
      setCreateExOpen(false)
      setCreateExKey('')
      setCreateExReason('')
    } catch {
      // toast 由外层处理
    } finally {
      setCreateExSubmitting(false)
    }
  }

  const handleRevokeClick = async (ex: ComplianceExemption) => {
    const ok = await confirmDialog({
      title: '撤销规则豁免',
      content: `确认撤销规则 [${ex.check_key}] 的合规豁免吗？撤销后下次巡检将按标准基线重新校验。`,
      type: 'danger',
      confirmText: '确认撤销',
    })
    if (!ok) return
    await onRevokeExemption(activeRepo.id, ex.id)
  }

  const renderExemptionsSection = () => (
    <div className="code-mrepo-comp-dim-card">
      <div className="code-mrepo-comp-dim-header">
        <span>
          <ShieldCheck size={14} style={{ verticalAlign: 'text-bottom', marginRight: 6 }} />
          合规规则豁免台账（R5，{exemptions.length} 条）
        </span>
        {isAdmin && (
          <button
            type="button"
            onClick={() => {
              setCreateExKey('')
              setCreateExExpiresAt(defaultRenewDate())
              setCreateExReason('')
              setCreateExOpen(true)
            }}
            className="btn btn-secondary btn-small"
          >
            <Plus size={12} /> 新增豁免
          </button>
        )}
      </div>

      {exemptions.length === 0 ? (
        <div className="code-mrepo-comp-item-values" style={{ padding: '12px 14px' }}>
          当前仓库暂无合规豁免记录
        </div>
      ) : (
        <div className="code-mrepo-comp-item-list">
          {exemptions.map((ex) => {
            const daysLeft = computeExemptionDaysLeft(ex.expires_at)
            const expiringSoon = isExemptionExpiringSoon(ex.expires_at, ex.status, 7)
            return (
              <div key={ex.id} className="code-mrepo-comp-item">
                <div className="code-mrepo-comp-item-main">
                  <div className="code-mrepo-comp-item-top">
                    <span
                      className={`code-badge ${
                        ex.status === 'approved'
                          ? expiringSoon
                            ? 'code-badge--warning'
                            : 'code-badge--success'
                          : 'code-badge--muted'
                      }`}
                    >
                      {ex.status === 'approved' ? '生效中' : ex.status}
                    </span>
                    {expiringSoon && (
                      <span className="code-badge code-badge--danger">
                        <CalendarClock size={12} /> 即将到期（剩 {daysLeft ?? 0} 天）
                      </span>
                    )}
                    <span className="code-mrepo-comp-item-key">{ex.check_key}</span>
                  </div>
                  <div className="code-mrepo-comp-item-values">
                    <span>失效时间：{formatShortDate(ex.expires_at)}</span>
                    <span>理由：{ex.reason || '-'}</span>
                  </div>
                </div>
                {isAdmin && ex.status === 'approved' && (
                  <div className="code-mrepo-comp-item-actions">
                    <button
                      type="button"
                      onClick={() => openRenewModal(ex)}
                      className="btn btn-primary btn-small"
                    >
                      <CalendarClock size={12} /> 续期
                    </button>
                    <button
                      type="button"
                      onClick={() => handleRevokeClick(ex)}
                      className="btn btn-danger btn-small"
                    >
                      <Trash2 size={12} /> 撤销
                    </button>
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}

      <Modal
        open={renewTarget !== null}
        onClose={() => setRenewTarget(null)}
        title={`续期合规规则豁免${renewTarget ? ` (${renewTarget.check_key})` : ''}`}
        footer={null}
      >
        <form onSubmit={handleRenewSubmit} className="code-mrepo-form">
          <div className="code-mrepo-field-group">
            <label className="code-mrepo-label">新失效日期</label>
            <input
              type="date"
              required
              value={renewExpiresAt}
              onChange={(e) => setRenewExpiresAt(e.target.value)}
              className="code-mrepo-input"
            />
          </div>
          <div className="code-mrepo-field-group">
            <label className="code-mrepo-label">续期原因说明</label>
            <textarea
              rows={2}
              value={renewReason}
              onChange={(e) => setRenewReason(e.target.value)}
              className="code-mrepo-textarea"
              placeholder="请输入续期依据或后续整改计划"
            />
          </div>
          <div className="code-mrepo-form-actions">
            <button type="button" onClick={() => setRenewTarget(null)} className="btn btn-secondary">
              取消
            </button>
            <button type="submit" className="btn btn-primary" disabled={renewSubmitting}>
              {renewSubmitting ? '保存中...' : '确认续期'}
            </button>
          </div>
        </form>
      </Modal>

      <Modal
        open={createExOpen}
        onClose={() => setCreateExOpen(false)}
        title="新增仓库合规规则豁免"
        footer={null}
      >
        <form onSubmit={handleCreateExSubmit} className="code-mrepo-form">
          <div className="code-mrepo-field-group">
            <label className="code-mrepo-label">检查项 Key (check_key)</label>
            <input
              type="text"
              required
              value={createExKey}
              onChange={(e) => setCreateExKey(e.target.value)}
              className="code-mrepo-input"
              placeholder="例如：stale_unmerged_limit"
            />
          </div>
          <div className="code-mrepo-field-group">
            <label className="code-mrepo-label">失效日期</label>
            <input
              type="date"
              required
              value={createExExpiresAt}
              onChange={(e) => setCreateExExpiresAt(e.target.value)}
              className="code-mrepo-input"
            />
          </div>
          <div className="code-mrepo-field-group">
            <label className="code-mrepo-label">豁免理由</label>
            <textarea
              rows={2}
              required
              value={createExReason}
              onChange={(e) => setCreateExReason(e.target.value)}
              className="code-mrepo-textarea"
              placeholder="请填写技术原因及替代管控措施"
            />
          </div>
          <div className="code-mrepo-form-actions">
            <button type="button" onClick={() => setCreateExOpen(false)} className="btn btn-secondary">
              取消
            </button>
            <button type="submit" className="btn btn-primary" disabled={createExSubmitting}>
              {createExSubmitting ? '提交中...' : '确认新增'}
            </button>
          </div>
        </form>
      </Modal>
    </div>
  )

  if (isLoading && !report) {
    return (
      <div className="code-mrepo-comp-loading">
        <RefreshCw size={16} className="animate-spin" />
        正在加载仓库合规诊断报告...
      </div>
    )
  }

  const renderRemediationLogsSection = () => {
    if (remediationLogs.length === 0) return null
    return (
      <div className="code-mrepo-comp-logs-card">
        <button
          type="button"
          onClick={() => setLogsExpanded((prev) => !prev)}
          className="code-mrepo-comp-logs-toggle"
        >
          <span className="code-mrepo-comp-logs-toggle-left">
            <History size={14} />
            修复与快照回滚历史流水（{remediationLogs.length} 条）
          </span>
          {logsExpanded ? <ChevronUp size={14} /> : <ChevronDown size={14} />}
        </button>

        {logsExpanded && (
          <div className="code-mrepo-comp-logs-list">
            {remediationLogs.map((logItem) => {
              const stMeta = LOG_STATUS_META[logItem.status] || {
                text: logItem.status,
                cls: 'code-badge code-badge--muted',
              }
              const rollbackable = canOperate && canRollbackRemediationLog(logItem)
              const isRollingBackThis = rollingBackLogId === logItem.id
              return (
                <div key={logItem.id} className="code-mrepo-comp-log-entry">
                  <div className="code-mrepo-comp-log-top">
                    <div className="code-mrepo-comp-log-meta">
                      <strong>#{logItem.id}</strong>
                      <span className="code-badge code-badge--info">
                        {ACTION_LABEL[logItem.action_type] || logItem.action_type}
                      </span>
                      <span className={stMeta.cls}>{stMeta.text}</span>
                      {logItem.rollback_from_id && (
                        <span>关联 #{logItem.rollback_from_id}</span>
                      )}
                      <span>操作人：{logItem.operator_name || `ID:${logItem.operator_id}`}</span>
                      {logItem.exec_identity && (
                        <span
                          className={`code-badge ${
                            logItem.exec_identity.startsWith('user:')
                              ? 'code-badge--success'
                              : 'code-badge--muted'
                          }`}
                          title="实际调用 CodeHub 的身份：user=操作人本人 OAuth 凭证，service=平台服务账号回落"
                        >
                          身份：{logItem.exec_identity}
                        </span>
                      )}
                      <span>
                        {logItem.created_at
                          ? new Date(logItem.created_at).toLocaleString('zh-CN', { hour12: false })
                          : ''}
                      </span>
                    </div>
                    {rollbackable && (
                      <button
                        type="button"
                        disabled={isRollingBackThis}
                        onClick={() => onRollbackRemediation(activeRepo.id, logItem)}
                        className="btn btn-secondary btn-small"
                      >
                        <RotateCcw size={12} className={isRollingBackThis ? 'animate-spin' : ''} />
                        {isRollingBackThis ? '回滚中...' : '基于快照回滚'}
                      </button>
                    )}
                  </div>

                  {Array.isArray(logItem.item_results) && logItem.item_results.length > 0 && (
                    <div className="code-mrepo-comp-log-items">
                      {logItem.item_results.map((it) => (
                        <div key={it.check_key} className="code-mrepo-comp-log-item-row">
                          <span className="code-mrepo-comp-log-item-name">
                            {it.label || it.check_key}（{it.status}）
                          </span>
                          <span>
                            {it.before_value || '-'} → {it.target_value || '-'}
                          </span>
                          {it.error_reason && (
                            <span className="code-mrepo-comp-log-item-err">
                              {it.error_reason}
                            </span>
                          )}
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        )}
      </div>
    )
  }

  if (!report) {
    return (
      <div className="code-mrepo-comp-wrap">
        <div className="code-mrepo-comp-empty">
          <ShieldAlert size={28} />
          <div>该仓库尚无合规巡检报告</div>
          {canOperate && (
            <div className="code-mrepo-comp-empty-actions">
              <button
                type="button"
                onClick={() => onOpenRemediationModal(activeRepo.id)}
                className="btn btn-primary btn-small"
              >
                <Sparkles size={13} /> 一键合格
              </button>
              <button
                type="button"
                disabled={isAuditing}
                onClick={() => onTriggerComplianceAudit(activeRepo.id)}
                className="btn btn-secondary btn-small"
              >
                <RefreshCw size={13} className={isAuditing ? 'animate-spin' : ''} />
                {isAuditing ? '巡检中...' : '立即复检'}
              </button>
            </div>
          )}
        </div>
        {renderExemptionsSection()}
        {renderRemediationLogsSection()}
      </div>
    )
  }

  const summary = summarizeComplianceReport(report)
  const groups = groupChecksByDimension(report.details)
  const gradeTone = getComplianceGradeTone(report.grade)
  const recentHistory = history.slice(-7)

  return (
    <div className="code-mrepo-comp-wrap">
      <div className="code-mrepo-comp-summary">
        <div className="code-mrepo-comp-score-block">
          <div className={`code-mrepo-comp-grade-circle code-mrepo-comp-grade-circle--${gradeTone}`}>
            {report.grade}
          </div>
          <div className="code-mrepo-comp-score-meta">
            <div className="code-mrepo-comp-score-title">
              <span>合规评分：{report.score} 分</span>
              {summary.hasCriticalFailure && (
                <span className="code-badge code-badge--danger">红线未过</span>
              )}
            </div>
            <div className="code-mrepo-comp-score-sub">
              最近巡检时间：
              {report.audited_at
                ? new Date(report.audited_at).toLocaleString('zh-CN', { hour12: false })
                : '未知'}
              {report.baseline?.name ? ` · 基线: ${report.baseline.name}` : ''}
            </div>
          </div>
        </div>

        <div className="code-mrepo-comp-counts">
          <span className="code-mrepo-comp-pill code-mrepo-comp-pill--passed">
            通过 {summary.passed}
          </span>
          <span className="code-mrepo-comp-pill code-mrepo-comp-pill--failed">
            未通过 {summary.failed}
          </span>
          {summary.unknown > 0 && (
            <span className="code-mrepo-comp-pill code-mrepo-comp-pill--unknown">
              未知 {summary.unknown}
            </span>
          )}
          {summary.exempted > 0 && (
            <span className="code-mrepo-comp-pill code-mrepo-comp-pill--exempted">
              豁免 {summary.exempted}
            </span>
          )}
          {canOperate && (
            <>
              <button
                type="button"
                onClick={() => onOpenRemediationModal(activeRepo.id)}
                className="btn btn-primary btn-small"
              >
                <Sparkles size={13} /> 一键合格
              </button>
              <button
                type="button"
                disabled={isAuditing}
                onClick={() => onTriggerComplianceAudit(activeRepo.id)}
                className="btn btn-secondary btn-small"
              >
                <RefreshCw size={13} className={isAuditing ? 'animate-spin' : ''} />
                {isAuditing ? '复检中...' : '立即复检'}
              </button>
            </>
          )}
        </div>
      </div>

      {summary.unknown > 0 && (
        <div className="code-mrepo-comp-alert code-mrepo-comp-alert--warning">
          <AlertTriangle size={15} className="code-mrepo-comp-alert-icon--warning" />
          <div>
            <strong>部分检查项远端采集异常（共 {summary.unknown} 项），当前得分仅供参考。</strong>
            若错误提示包含 <code>CH.00401008</code>，请联系平台管理员为服务账号授予该代码仓访问或写权限
            {oauthEnabled ? '，也可点击上方「为当前仓库授权」以本人权限重新点击「立即复检」。' : '。'}
          </div>
        </div>
      )}

      {summary.hasCriticalFailure && (
        <div className="code-mrepo-comp-alert code-mrepo-comp-alert--danger">
          <ShieldAlert size={15} className="code-mrepo-comp-alert-icon--danger" />
          <div>
            <strong>存在关键红线（critical）规则未达标</strong>，建议优先整改以保障代码安全与评审防线。
          </div>
        </div>
      )}

      {recentHistory.length > 0 && (
        <div className="code-mrepo-comp-history">
          <div className="code-mrepo-comp-history-title">
            <History size={13} /> 近 90 天按日快照趋势（最近 {recentHistory.length} 次）
          </div>
          <div className="code-mrepo-comp-history-list">
            {recentHistory.map((item) => (
              <span key={item.id} className="code-mrepo-comp-history-chip">
                <span className="code-mrepo-comp-history-date">
                  {item.snapshot_date || item.audited_at.slice(0, 10)}
                </span>
                <strong>{item.grade}</strong>
                <span>{item.score}分</span>
              </span>
            ))}
          </div>
        </div>
      )}

      {groups.map((group) => {
        const passedInDim = group.items.filter((i) => {
          const st = normalizeCheckStatus(i)
          return st === 'passed' || st === 'exempted'
        }).length

        return (
          <div key={group.dimension} className="code-mrepo-comp-dim-card">
            <div className="code-mrepo-comp-dim-header">
              <span>{group.label}</span>
              <span className="code-mrepo-comp-dim-count">
                通过 {passedInDim} / {group.items.length}
              </span>
            </div>

            <div className="code-mrepo-comp-item-list">
              {group.items.map((item) => {
                const st = normalizeCheckStatus(item)
                const meta = STATUS_META[st]
                const sev = SEVERITY_LABEL[item.severity] || {
                  text: item.severity || '一般',
                  cls: 'code-badge code-badge--muted',
                }
                const showEditGuide = st === 'failed' && METADATA_GUIDED_KEYS.has(item.check_key)
                const showBranchGuide =
                  st === 'failed' && BRANCH_HYGIENE_GUIDED_KEYS.has(item.check_key)

                return (
                  <div key={item.check_key} className="code-mrepo-comp-item">
                    <div className="code-mrepo-comp-item-main">
                      <div className="code-mrepo-comp-item-top">
                        <span className={meta.badgeClass}>
                          {meta.icon} {meta.text}
                        </span>
                        <span className={sev.cls}>{sev.text}</span>
                        <span className="code-mrepo-comp-item-label">{item.label}</span>
                        <span className="code-mrepo-comp-item-key">{item.check_key}</span>
                      </div>
                      <div className="code-mrepo-comp-item-values">
                        <span>当前值：{item.current_value || '-'}</span>
                        <span>期望值：{item.expected_value || '-'}</span>
                      </div>
                      {st === 'unknown' && item.error_reason && (
                        <div className="code-mrepo-comp-item-error">
                          异常原因：{item.error_reason}
                        </div>
                      )}
                    </div>

                    {(showEditGuide || showBranchGuide) && (
                      <div className="code-mrepo-comp-item-actions">
                        {showEditGuide && canOperate && (
                          <button
                            type="button"
                            onClick={() => onOpenEditDrawer(activeRepo)}
                            className="btn btn-secondary btn-small"
                          >
                            <Edit3 size={12} /> 编辑元数据
                          </button>
                        )}
                        {showBranchGuide && (
                          <button
                            type="button"
                            onClick={() => onSwitchTab('branches')}
                            className="btn btn-secondary btn-small"
                          >
                            <GitBranch size={12} /> 分支清理
                          </button>
                        )}
                      </div>
                    )}
                  </div>
                )
              })}
            </div>
          </div>
        )
      })}

      {renderExemptionsSection()}
      {renderRemediationLogsSection()}
    </div>
  )
}
