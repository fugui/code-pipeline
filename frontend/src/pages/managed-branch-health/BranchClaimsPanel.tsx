import React, { useCallback, useEffect, useState } from 'react'
import { Modal, useConfirm, useToast } from '@code/common'
import {
  CheckCircle2,
  Download,
  Hand,
  RefreshCw,
  Send,
} from 'lucide-react'
import type { BranchClaimItem } from '../../types'
import {
  batchNotifyBranchClaims,
  claimBranch,
  downloadBranchClaimsCsv,
  getErrorMessage,
  listBranchClaims,
} from '../../api'
import { formatDateTime, formatShortDate } from '../../utils/governanceHelpers'
import { ExternalRepoLink } from '../../components/RepoExternalLink'
import { deriveBranchWebUrl, normalizeRepoWebUrl } from '../../utils/repoLinks'

interface BranchClaimsPanelProps {
  isAdmin: boolean
  apiBase: string
  token: string
  initialClaimToken?: string
}

const CLAIM_STATUS_LABELS: Record<string, { label: string; cls: string }> = {
  unclaimed: { label: '待认领', cls: 'code-badge--warning' },
  claimed: { label: '已认领', cls: 'code-badge--info' },
  overdue: { label: '已超期升级', cls: 'code-badge--danger' },
  cleanup_candidate: { label: '清理候选(>365d)', cls: 'code-badge--danger' },
  resolved: { label: '已处置完结', cls: 'code-badge--success' },
}

const ACTION_LABELS: Record<string, string> = {
  merge: '计划合并入主干',
  delete: '确认无用可删除',
  keep: '阶段性保留看护',
}

function defaultDeadlineStr(): string {
  return new Date(Date.now() + 14 * 24 * 60 * 60 * 1000).toISOString().slice(0, 10)
}

export const BranchClaimsPanel: React.FC<BranchClaimsPanelProps> = ({
  isAdmin,
  apiBase,
  token,
  initialClaimToken = '',
}) => {
  const { showToast } = useToast()
  const confirmDialog = useConfirm()

  const [claims, setClaims] = useState<BranchClaimItem[]>([])
  const [loading, setLoading] = useState(false)
  const [statusFilter, setStatusFilter] = useState<string>('all')
  const [onlyMine, setOnlyMine] = useState(false)
  const [searchQuery, setSearchQuery] = useState('')
  const [claimTokenFilter, setClaimTokenFilter] = useState(initialClaimToken)
  const [notifyingBatch, setNotifyingBatch] = useState(false)

  // 一键认领弹窗状态
  const [claimingItem, setClaimingItem] = useState<BranchClaimItem | null>(null)
  const [expectedAction, setExpectedAction] = useState<'merge' | 'delete' | 'keep'>('merge')
  const [expectedDeadline, setExpectedDeadline] = useState<string>(() => defaultDeadlineStr())
  const [claimReason, setClaimReason] = useState('')
  const [submittingClaim, setSubmittingClaim] = useState(false)
  const [autoOpenedToken, setAutoOpenedToken] = useState(false)

  const loadClaims = useCallback(async () => {
    setLoading(true)
    try {
      const list = await listBranchClaims(
        {
          status: statusFilter !== 'all' ? statusFilter : undefined,
          only_mine: onlyMine,
          claim_token: claimTokenFilter.trim() || undefined,
          search: searchQuery.trim() || undefined,
        },
        { apiBase, token },
      )
      const normalized = Array.isArray(list) ? list : []
      setClaims(normalized)
      if (initialClaimToken && !autoOpenedToken && normalized.length > 0) {
        const hit = normalized.find((c) => c.claim_token === initialClaimToken) || normalized[0]
        if (hit && hit.status !== 'resolved') {
          setClaimingItem(hit)
          setExpectedAction(
            hit.expected_action === 'delete' || hit.expected_action === 'keep'
              ? hit.expected_action
              : 'merge',
          )
          setExpectedDeadline(
            hit.expected_deadline ? hit.expected_deadline.slice(0, 10) : defaultDeadlineStr(),
          )
          setClaimReason(hit.reason || '')
        }
        setAutoOpenedToken(true)
      }
    } catch (err) {
      showToast(getErrorMessage(err, '加载未合并分支认领台账失败'), 'error')
    } finally {
      setLoading(false)
    }
  }, [
    apiBase,
    token,
    statusFilter,
    onlyMine,
    claimTokenFilter,
    searchQuery,
    initialClaimToken,
    autoOpenedToken,
    showToast,
  ])

  useEffect(() => {
    void loadClaims()
  }, [loadClaims])

  const openClaimModal = (item: BranchClaimItem) => {
    setClaimingItem(item)
    setExpectedAction(
      item.expected_action === 'delete' || item.expected_action === 'keep'
        ? item.expected_action
        : 'merge',
    )
    setExpectedDeadline(
      item.expected_deadline ? item.expected_deadline.slice(0, 10) : defaultDeadlineStr(),
    )
    setClaimReason(item.reason || '')
  }

  const handleSubmitClaim = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!claimingItem) return
    if (!expectedDeadline) {
      showToast('请选择承诺解决截止日期', 'warning')
      return
    }
    if (!claimReason.trim()) {
      showToast('请填写保留或处置说明', 'warning')
      return
    }
    setSubmittingClaim(true)
    try {
      await claimBranch(
        {
          claim_id: claimingItem.id,
          expected_action: expectedAction,
          expected_deadline: expectedDeadline,
          reason: claimReason.trim(),
        },
        { apiBase, token },
      )
      showToast(`已认领分支 ${claimingItem.repo_name} / ${claimingItem.branch_name}`, 'success')
      setClaimingItem(null)
      await loadClaims()
    } catch (err) {
      showToast(getErrorMessage(err, '提交认领失败'), 'error')
    } finally {
      setSubmittingClaim(false)
    }
  }

  const handleBatchNotify = async () => {
    const confirmed = await confirmDialog({
      title: '确认批量发起未合并分支认领通知',
      content: '将为全平台超 90 天未合并分支创建认领单，并向最后提交人/仓库 Owner 发送带直链的站内通知。是否继续？',
      confirmText: '立即通知',
    })
    if (!confirmed) return

    setNotifyingBatch(true)
    try {
      const res = await batchNotifyBranchClaims({ min_stale_days: 90 }, { apiBase, token })
      showToast(
        `批量通知完成：已发 ${res.notified_count} 条，跳过 ${res.skipped_count} 条`,
        'success',
      )
      await loadClaims()
    } catch (err) {
      showToast(getErrorMessage(err, '批量通知失败'), 'error')
    } finally {
      setNotifyingBatch(false)
    }
  }

  const handleExportCsv = async () => {
    try {
      await downloadBranchClaimsCsv(
        {
          status: statusFilter !== 'all' ? statusFilter : undefined,
          only_mine: onlyMine,
          search: searchQuery.trim() || undefined,
        },
        { apiBase, token },
      )
      showToast('认领台账 CSV 导出成功', 'success')
    } catch (err) {
      showToast(getErrorMessage(err, '导出 CSV 失败'), 'error')
    }
  }

  return (
    <div className="code-branch-health-panel-scroll">
      <div className="code-card code-branch-health-panel-card">
        <div className="code-branch-health-panel-header">
          <div>
            <h3 className="code-branch-health-section-title">R4 未合并僵死分支认领与超期升级台账</h3>
            <p className="code-branch-health-panel-desc">
              所有未合并分支均不纳入批量强制删除，而是通过作者邮箱→Owner 匹配发站内直链认领；超期未处理将分级升级至部门负责人，超过 365 天未认领进删除候选清单。
            </p>
          </div>
          <div className="code-branch-health-header-actions">
            <button
              type="button"
              onClick={loadClaims}
              disabled={loading}
              className="btn btn-secondary btn-small"
            >
              <RefreshCw size={14} className={loading ? 'animate-spin' : ''} /> 刷新
            </button>
            <button type="button" onClick={handleExportCsv} className="btn btn-secondary btn-small">
              <Download size={14} /> 导出台账 CSV
            </button>
            {isAdmin && (
              <button
                type="button"
                onClick={handleBatchNotify}
                disabled={notifyingBatch}
                className="btn btn-primary btn-small"
              >
                <Send size={14} /> {notifyingBatch ? '通知中...' : '批量通知待认领'}
              </button>
            )}
          </div>
        </div>

        <div className="code-branch-health-cleanup-filters">
          <select
            className="code-select"
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value)}
            aria-label="按认领状态筛选"
          >
            <option value="all">全部状态</option>
            <option value="unclaimed">待认领</option>
            <option value="claimed">已认领</option>
            <option value="overdue">已超期升级</option>
            <option value="cleanup_candidate">清理候选 (&gt;365d)</option>
            <option value="resolved">已处置完结</option>
          </select>

          <input
            type="text"
            className="code-input"
            placeholder="搜索仓库、分支、提交人或说明..."
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
          />

          <label className="code-branch-health-inline-label">
            <input
              type="checkbox"
              checked={onlyMine}
              onChange={(e) => setOnlyMine(e.target.checked)}
            />
            <span>仅看我认领的</span>
          </label>

          {claimTokenFilter && (
            <button
              type="button"
              onClick={() => setClaimTokenFilter('')}
              className="btn btn-secondary btn-small"
            >
              清除单据直链过滤
            </button>
          )}
        </div>

        <div className="code-branch-health-table-wrap">
          <table className="code-table code-branch-health-table">
            <thead>
              <tr>
                <th>仓库 / 分支</th>
                <th>最后提交人与邮箱</th>
                <th>状态 / 升级等级</th>
                <th>认领人与处置承诺</th>
                <th>说明</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              {claims.length === 0 ? (
                <tr>
                  <td colSpan={6} style={{ textAlign: 'center', padding: 32 }}>
                    {loading ? '正在加载认领台账...' : '暂无符合筛选条件的未合并分支认领记录'}
                  </td>
                </tr>
              ) : (
                claims.map((c) => {
                  const st = CLAIM_STATUS_LABELS[c.status] || {
                    label: c.status,
                    cls: 'code-badge--muted',
                  }
                  return (
                    <tr key={c.id}>
                      <td>
                        <div className="code-repo-group-cell">
                          <ExternalRepoLink
                            href={normalizeRepoWebUrl(c.repo_url)}
                            label={c.repo_name}
                            variant="primary"
                            iconSize={12}
                          />
                          <ExternalRepoLink
                            href={deriveBranchWebUrl(c.repo_url, c.branch_name)}
                            label={c.branch_name}
                            variant="muted"
                            iconSize={11}
                            className="code-repo-group-cell__sub"
                          />
                        </div>
                      </td>
                      <td>
                        {c.last_author || '-'}
                        {c.last_author_email && (
                          <div className="code-branch-health-subtext">{c.last_author_email}</div>
                        )}
                        <div className="code-branch-health-subtext">
                          提交：{formatShortDate(c.last_commit_time)}
                        </div>
                      </td>
                      <td>
                        <span className={`code-badge ${st.cls}`}>{st.label}</span>
                        {c.escalation_level > 0 && (
                          <div className="code-branch-health-subtext">
                            升级级别 L{c.escalation_level}
                          </div>
                        )}
                      </td>
                      <td>
                        {c.claimant ? (
                          <div>{c.claimant.name || c.claimant.username}</div>
                        ) : (
                          <span className="code-branch-health-subtext">未认领</span>
                        )}
                        {c.expected_action && (
                          <div className="code-branch-health-subtext">
                            {ACTION_LABELS[c.expected_action] || c.expected_action} · 截止{' '}
                            {formatShortDate(c.expected_deadline)}
                          </div>
                        )}
                      </td>
                      <td>{c.reason || '-'}</td>
                      <td>
                        {c.status === 'resolved' ? (
                          <span className="code-badge code-badge--success">
                            <CheckCircle2 size={12} /> 已闭环
                          </span>
                        ) : (
                          <button
                            type="button"
                            onClick={() => openClaimModal(c)}
                            className="btn btn-primary btn-small"
                          >
                            <Hand size={13} /> {c.claimant_id ? '更新承诺' : '立即认领'}
                          </button>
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

      <Modal
        open={claimingItem !== null}
        onClose={() => setClaimingItem(null)}
        title={`认领未合并分支${claimingItem ? ` — ${claimingItem.repo_name} / ${claimingItem.branch_name}` : ''}`}
        footer={null}
      >
        <form onSubmit={handleSubmitClaim} className="code-branch-health-claim-form">
          {claimingItem && (
            <div className="code-branch-health-subtext">
              最后提交人：{claimingItem.last_author || '-'}（{claimingItem.last_author_email || '无邮箱'}）· 提交时间：
              {formatDateTime(claimingItem.last_commit_time)}
            </div>
          )}

          <div className="code-branch-health-form-field">
            <label htmlFor="claim-action">预计处置动作</label>
            <select
              id="claim-action"
              className="code-select"
              value={expectedAction}
              onChange={(e) => {
                const v = e.target.value
                setExpectedAction(v === 'delete' || v === 'keep' ? v : 'merge')
              }}
            >
              <option value="merge">计划合入主干 (merge)</option>
              <option value="delete">确认废弃可删除 (delete)</option>
              <option value="keep">阶段性保留分支 (keep)</option>
            </select>
          </div>

          <div className="code-branch-health-form-field">
            <label htmlFor="claim-deadline">承诺完成 / 复核截止日期 *</label>
            <input
              id="claim-deadline"
              type="date"
              required
              value={expectedDeadline}
              onChange={(e) => setExpectedDeadline(e.target.value)}
              className="code-input"
            />
          </div>

          <div className="code-branch-health-form-field">
            <label htmlFor="claim-reason">保留/处置说明 *</label>
            <textarea
              id="claim-reason"
              rows={3}
              required
              value={claimReason}
              onChange={(e) => setClaimReason(e.target.value)}
              className="code-input"
              placeholder="请说明当前分支对应的需求编号、合入计划或保留依据"
            />
          </div>

          <div className="code-branch-health-header-actions" style={{ justifyContent: 'flex-end' }}>
            <button
              type="button"
              onClick={() => setClaimingItem(null)}
              className="btn btn-secondary"
            >
              取消
            </button>
            <button type="submit" className="btn btn-primary" disabled={submittingClaim}>
              {submittingClaim ? '提交中...' : '确认提交认领'}
            </button>
          </div>
        </form>
      </Modal>
    </div>
  )
}
