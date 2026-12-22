import React, { useCallback, useEffect, useMemo, useState } from 'react'
import { Drawer, Pagination, getDepartmentDisplayPath, useConfirm, usePagination, useToast } from '@code/common'
import {
  AlertTriangle,
  Archive,
  CheckCircle2,
  Clock,
  Eye,
  FileText,
  GitBranch,
  Layers,
  RefreshCw,
  RotateCcw,
  Server,
  ShieldCheck,
  Undo2,
  XCircle,
} from 'lucide-react'
import type { ApprovalCapabilities, ArchiveEvidenceSnapshot, ManagedRepoApproval } from '../types'
import {
  getApprovalCapabilities,
  getErrorMessage,
  listManagedApprovals,
  retryManagedApprovalProvision,
  reviewManagedApproval,
  withdrawManagedApproval,
} from '../api'
import { ReviewerConfigPanel } from './managed-approvals/ReviewerConfigPanel'
import { usePipelineNavigate } from '../utils/routing'
import { ExternalRepoLink } from '../components/RepoExternalLink'
import { deriveGroupWebUrl, normalizeRepoWebUrl } from '../utils/repoLinks'
import './ManagedApprovals.css'

type ApprovalStatusFilter = 'pending' | 'approved' | 'rejected' | 'withdrawn' | 'all'
type ApprovalTypeFilter = 'repo_create' | 'arch_bind' | 'protected_branch' | 'archive' | 'all'
type ApprovalViewMode = 'pending_my_review' | 'mine' | 'all'
type ActivePageTab = 'approvals' | 'reviewers'

function parseArchiveEvidence(raw: ManagedRepoApproval['archive_evidence']): ArchiveEvidenceSnapshot | null {
  if (!raw) return null
  if (typeof raw === 'string') {
    try {
      const parsed = JSON.parse(raw) as unknown
      return parsed && typeof parsed === 'object' ? (parsed as ArchiveEvidenceSnapshot) : null
    } catch {
      return null
    }
  }
  return typeof raw === 'object' ? raw : null
}

interface ManagedApprovalsProps {
  isAdmin?: boolean
  apiBase: string
  token: string
}

export const ManagedApprovals: React.FC<ManagedApprovalsProps> = ({ apiBase, token }) => {
  const { showToast } = useToast()
  const confirmDialog = useConfirm()
  const { navigateModule } = usePipelineNavigate()

  const [activeTab, setActiveTab] = useState<ActivePageTab>('approvals')
  const [capabilities, setCapabilities] = useState<ApprovalCapabilities | null>(null)
  const [capsLoaded, setCapsLoaded] = useState(false)
  const [viewMode, setViewMode] = useState<ApprovalViewMode>('mine')

  const [approvals, setApprovals] = useState<ManagedRepoApproval[]>([])
  const [statusFilter, setStatusFilter] = useState<ApprovalStatusFilter>('pending')
  const [typeFilter, setTypeFilter] = useState<ApprovalTypeFilter>('all')
  const [loading, setLoading] = useState(false)

  const { page: currentPage, pageSize, setPage: setCurrentPage } = usePagination({ defaultPageSize: 25 })

  const [selectedApproval, setSelectedApproval] = useState<ManagedRepoApproval | null>(null)
  const [decisionAction, setDecisionAction] = useState<'approve' | 'reject' | null>(null)
  const [comment, setComment] = useState('')
  const [isProcessing, setIsProcessing] = useState(false)

  const notifySidebarBadgeRefresh = useCallback(() => {
    window.dispatchEvent(new CustomEvent('pipeline:approval-updated'))
  }, [])

  const fetchCapabilities = useCallback(
    async (applyDefaultView = false) => {
      try {
        const caps = await getApprovalCapabilities({ apiBase, token })
        setCapabilities(caps)
        if (applyDefaultView) {
          if (caps.is_reviewer) {
            setViewMode('pending_my_review')
          } else if (caps.can_manage_reviewers) {
            setViewMode('all')
          } else {
            setViewMode('mine')
          }
        }
      } catch (err) {
        console.error('Failed to fetch approval capabilities:', err)
      } finally {
        setCapsLoaded(true)
      }
    },
    [apiBase, token],
  )

  const fetchApprovals = useCallback(async () => {
    setLoading(true)
    try {
      const effectiveStatus = viewMode === 'pending_my_review' ? 'pending' : statusFilter
      const data = await listManagedApprovals(
        { status: effectiveStatus, type: typeFilter, view: viewMode },
        { apiBase, token },
      )
      setApprovals(Array.isArray(data) ? data : [])
    } catch (err) {
      console.error('Failed to fetch approvals:', err)
    } finally {
      setLoading(false)
    }
  }, [apiBase, token, statusFilter, typeFilter, viewMode])

  useEffect(() => {
    fetchCapabilities(true)
  }, [fetchCapabilities])

  useEffect(() => {
    if (!capsLoaded) return
    setCurrentPage(1)
    fetchApprovals()
  }, [capsLoaded, fetchApprovals, setCurrentPage])

  const paginatedApprovals = useMemo(() => {
    const start = (currentPage - 1) * pageSize
    return approvals.slice(start, start + pageSize)
  }, [approvals, currentPage, pageSize])

  const openDrawer = (app: ManagedRepoApproval) => {
    setSelectedApproval(app)
    setDecisionAction(null)
    setComment('')
  }

  const closeModal = () => {
    setSelectedApproval(null)
    setDecisionAction(null)
    setComment('')
  }

  const handleActionSubmit = async (targetAction: 'approve' | 'reject') => {
    if (!selectedApproval) return

    if (targetAction === 'reject' && !comment.trim()) {
      showToast('驳回时必须填写驳回理由说明', 'error')
      return
    }

    setIsProcessing(true)
    try {
      const updated = await reviewManagedApproval(selectedApproval.id, targetAction, comment.trim(), { apiBase, token })
      if (targetAction === 'approve' && updated.provision_status === 'partial_failed') {
        showToast(
          selectedApproval.type === 'arch_bind'
            ? '审批已通过，但同步至 CodeBench 或绑定架构元素失败，请在详情中点击重试补偿'
            : selectedApproval.type === 'archive'
              ? '归档审批已通过，但同步外部归档或台账状态部分失败，请在详情中点击重试补偿'
              : '代码仓已创建，但同步至 CodeBench 或绑定架构元素失败，请在详情中点击重试补偿',
          'warning',
        )
        setSelectedApproval(updated)
      } else {
        const approveMsg =
          selectedApproval.type === 'arch_bind'
            ? '已核准通过，自动完成架构元素绑定与 CodeBench 台账纳管'
            : selectedApproval.type === 'archive'
              ? '已核准通过，已完成代码仓软归档与同步联动'
              : selectedApproval.type === 'repo_create'
                ? '已核准通过，自动完成物理创建与相关台账配置'
                : '已核准通过，已自动下发保护分支规则'
        showToast(targetAction === 'approve' ? approveMsg : '已成功驳回申请单', 'success')
        closeModal()
      }
      await Promise.all([fetchApprovals(), fetchCapabilities(false)])
      notifySidebarBadgeRefresh()
    } catch (err) {
      showToast(`操作失败: ${getErrorMessage(err, '未知错误')}`, 'error')
    } finally {
      setIsProcessing(false)
    }
  }

  const handleWithdraw = async (app: ManagedRepoApproval) => {
    const ok = await confirmDialog({
      title: '撤回审批申请',
      content: `确定要撤回审批单 #${app.id}（${app.repo_name || app.target_branch || ''}）吗？撤回后将释放所占用的架构元素与仓库名称。`,
      type: 'warning',
      confirmText: '确认撤回',
    })
    if (!ok) return

    setIsProcessing(true)
    try {
      await withdrawManagedApproval(app.id, { apiBase, token })
      showToast('已撤回审批申请，架构元素占位已释放', 'success')
      closeModal()
      await Promise.all([fetchApprovals(), fetchCapabilities(false)])
      notifySidebarBadgeRefresh()
    } catch (err) {
      showToast(`撤回失败: ${getErrorMessage(err)}`, 'error')
    } finally {
      setIsProcessing(false)
    }
  }

  const handleRetryProvision = async (app: ManagedRepoApproval) => {
    setIsProcessing(true)
    try {
      const updated = await retryManagedApprovalProvision(app.id, { apiBase, token })
      showToast('重试同步与架构元素绑定成功！', 'success')
      setSelectedApproval(updated)
      await fetchApprovals()
    } catch (err) {
      showToast(`重试同步失败: ${getErrorMessage(err)}`, 'error')
    } finally {
      setIsProcessing(false)
    }
  }

  const handleResubmit = (app: ManagedRepoApproval) => {
    closeModal()
    if (app.type === 'arch_bind' && app.repo_id) {
      navigateModule(`/managed-repos/hub?repo_id=${app.repo_id}&tab=links`)
      return
    }
    navigateModule('/managed-repos/hub', {
      state: { resubmitApproval: app },
    })
  }

  const renderArchSummaryBadges = (app: ManagedRepoApproval) => {
    if (app.type !== 'repo_create' && app.type !== 'arch_bind') return null
    if (app.arch_bind_mode === 'exempt') {
      return (
        <span className="badge code-approvals-pill code-approvals-pill--lang">
          <ShieldCheck size={11} /> 公共/工具仓豁免绑定
        </span>
      )
    }
    if (app.arch_bind_mode === 'existing' && Array.isArray(app.arch_bindings) && app.arch_bindings.length > 0) {
      return (
        <span className="badge code-approvals-pill code-approvals-pill--arch">
          <Layers size={11} /> 绑定 {app.arch_bindings.length} 个架构元素
        </span>
      )
    }
    return null
  }

  return (
    <div className="code-page code-approvals">
      {/* Header Banner */}
      <div className="glass-card code-page-header code-approvals-card">
        <div className="code-approvals-header-row">
          <div className="code-approvals-header">
            <div className="code-approvals-header-icon">
              <FileText size={22} />
            </div>
            <div>
              <h2 className="code-approvals-title">审批管理中心</h2>
              <p className="code-approvals-subtitle">
                采用独立审核人名单与架构元素强制绑定机制。审核通过后自动触发远程建仓、存量仓架构绑定、CodeBench 台账纳管与保护分支下发。
              </p>
            </div>
          </div>

          {capabilities?.can_manage_reviewers && (
            <div className="code-approvals-top-tabs">
              <button
                type="button"
                onClick={() => setActiveTab('approvals')}
                className={`btn code-approvals-top-tab-btn ${activeTab === 'approvals' ? 'btn-primary' : 'btn-secondary'}`}
              >
                <FileText size={15} /> 审批单据
              </button>
              <button
                type="button"
                onClick={() => setActiveTab('reviewers')}
                className={`btn code-approvals-top-tab-btn ${activeTab === 'reviewers' ? 'btn-primary' : 'btn-secondary'}`}
              >
                <ShieldCheck size={15} /> 审核人员配置
              </button>
            </div>
          )}
        </div>
      </div>

      {activeTab === 'reviewers' && capabilities?.can_manage_reviewers ? (
        <ReviewerConfigPanel
          apiBase={apiBase}
          token={token}
          onChanged={() => {
            fetchCapabilities(false)
            notifySidebarBadgeRefresh()
          }}
        />
      ) : (
        <div className="glass-card code-approvals-card code-page-main-card">
          <div className="code-page-toolbar code-approvals-toolbar">
            <div className="code-approvals-filters">
              <div className="code-approvals-view-tabs">
                {capabilities?.is_reviewer && (
                  <button
                    type="button"
                    onClick={() => setViewMode('pending_my_review')}
                    className={`btn code-approvals-view-tab-btn ${viewMode === 'pending_my_review' ? 'btn-primary' : 'btn-secondary'}`}
                  >
                    待我审批
                    {capabilities.pending_review_count > 0 && (
                      <span className="code-approvals-count-pill">{capabilities.pending_review_count}</span>
                    )}
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => setViewMode('mine')}
                  className={`btn code-approvals-view-tab-btn ${viewMode === 'mine' ? 'btn-primary' : 'btn-secondary'}`}
                >
                  我的申请
                </button>
                {(capabilities?.is_reviewer || capabilities?.can_manage_reviewers) && (
                  <button
                    type="button"
                    onClick={() => setViewMode('all')}
                    className={`btn code-approvals-view-tab-btn ${viewMode === 'all' ? 'btn-primary' : 'btn-secondary'}`}
                  >
                    全部单据
                  </button>
                )}
              </div>

              {viewMode !== 'pending_my_review' && (
                <>
                  <span className="code-approvals-filter-label code-approvals-filter-label--spaced">单据状态:</span>
                  <select
                    className="code-select code-approvals-select--status"
                    value={statusFilter}
                    onChange={e => setStatusFilter(e.target.value as ApprovalStatusFilter)}
                  >
                    <option value="pending">待审批 (Pending)</option>
                    <option value="approved">已通过 (Approved)</option>
                    <option value="rejected">已驳回 (Rejected)</option>
                    <option value="withdrawn">已撤回 (Withdrawn)</option>
                    <option value="all">全部状态</option>
                  </select>
                </>
              )}

              <span className="code-approvals-filter-label code-approvals-filter-label--spaced">类型:</span>
              <select
                className="code-select code-approvals-select--type"
                value={typeFilter}
                onChange={e => setTypeFilter(e.target.value as ApprovalTypeFilter)}
              >
                <option value="all">全部类型</option>
                <option value="repo_create">新建代码仓申请</option>
                <option value="arch_bind">架构绑定申请</option>
                <option value="archive">代码仓归档申请</option>
                <option value="protected_branch">保护分支申请</option>
              </select>
            </div>

            <button type="button" onClick={fetchApprovals} className="btn btn-secondary code-approvals-toolbar-btn">
              <RefreshCw size={15} className={loading ? 'animate-spin' : ''} /> 刷新
            </button>
          </div>

          {approvals.length === 0 ? (
            <div className="code-page-state code-approvals-empty">
              <FileText size={32} className="code-approvals-empty-icon" />
              <p className="code-approvals-empty-text">暂无相关审批单据记录</p>
            </div>
          ) : (
            <>
              <div className="code-table-wrap">
                <table className="table code-approvals-table">
                  <thead>
                    <tr>
                      <th>单据 ID</th>
                      <th>类型</th>
                      <th>目标名称 / 架构绑定</th>
                      <th>申请人</th>
                      <th>申请原因</th>
                      <th>状态</th>
                      <th>申请时间</th>
                      <th className="code-approvals-th--right">操作</th>
                    </tr>
                  </thead>
                  <tbody>
                    {paginatedApprovals.map(app => (
                      <tr key={app.id}>
                        <td className="code-approvals-id">#{app.id}</td>
                        <td>
                          {app.type === 'repo_create' ? (
                            <span className="badge badge-info code-approvals-badge--inline">
                              <Server size={12} /> 新建代码仓
                            </span>
                          ) : app.type === 'arch_bind' ? (
                            <span className="badge badge-success code-approvals-badge--inline">
                              <Layers size={12} /> 架构绑定
                            </span>
                          ) : app.type === 'archive' ? (
                            <span className="badge badge-danger code-approvals-badge--inline">
                              <Archive size={12} /> 归档审批
                            </span>
                          ) : (
                            <span className="badge badge-warning code-approvals-badge--inline">
                              <GitBranch size={12} /> 保护分支
                            </span>
                          )}
                        </td>
                        <td>
                          <div className="code-approvals-target-row">
                            <ExternalRepoLink
                              href={normalizeRepoWebUrl(app.repo?.http_url, app.repo?.ssh_url)}
                              label={
                                app.type === 'repo_create'
                                  ? app.repo_name || '-'
                                  : app.type === 'arch_bind' || app.type === 'archive'
                                    ? app.repo?.name || app.repo_name || `仓库 #${app.repo_id}`
                                    : `${app.repo?.name || app.repo_name || '仓库'} (${app.target_branch})`
                              }
                              variant="primary"
                              iconSize={12}
                            />
                            {app.type === 'repo_create' && (app.default_branch || app.target_branch) && (
                              <span className="badge code-approvals-pill code-approvals-pill--branch">
                                默认分支: {app.default_branch || app.target_branch || 'master'}
                              </span>
                            )}
                            {renderArchSummaryBadges(app)}
                            {app.language && (
                              <span className="badge code-approvals-pill code-approvals-pill--lang">
                                {app.language}
                              </span>
                            )}
                            {app.machine_type && app.machine_type.split(',').map((item, idx) => {
                              const trimmed = item.trim()
                              if (!trimmed) return null
                              return (
                                <span key={idx} className="badge code-approvals-pill code-approvals-pill--machine">
                                  {trimmed}
                                </span>
                              )
                            })}
                          </div>
                          {(app.group || app.subsystem) && (
                            <div className="code-approvals-subtext code-approvals-subtext--mt">
                              {app.group && (
                                <>
                                  归属组:{' '}
                                  <ExternalRepoLink
                                    href={deriveGroupWebUrl(app.repo?.http_url, app.repo?.ssh_url)}
                                    label={app.group.full_path}
                                    variant="muted"
                                    iconSize={11}
                                  />
                                </>
                              )}
                              {app.subsystem ? `${app.group ? ' | ' : ''}子系统: ${app.subsystem.name_cn || app.subsystem.name || app.subsystem.identifier}` : ''}
                              {app.owner ? ` | 责任人: ${app.owner.name || app.owner.username}` : ''}
                            </div>
                          )}
                        </td>
                        <td>
                          <div>{app.applicant?.name || `User #${app.applicant_id}`}</div>
                          <div className="code-approvals-subtext">
                            {app.applicant?.username ? `工号: ${app.applicant.username}` : `ID: #${app.applicant_id}`}
                          </div>
                        </td>
                        <td className="code-approvals-reason-cell" title={app.reason}>
                          {app.reason || '-'}
                        </td>
                        <td>
                          <div className="code-approvals-status-col">
                            {app.status === 'pending' && (
                              <span className="badge badge-warning code-approvals-badge--inline">
                                <Clock size={12} /> 待审批
                              </span>
                            )}
                            {app.status === 'approving' && (
                              <span className="badge badge-info code-approvals-badge--inline">
                                <RefreshCw size={12} className="animate-spin" /> 落地中
                              </span>
                            )}
                            {app.status === 'approved' && (
                              <span className="badge badge-success code-approvals-badge--inline">
                                <CheckCircle2 size={12} /> 已通过
                              </span>
                            )}
                            {app.status === 'rejected' && (
                              <span className="badge badge-danger code-approvals-badge--inline">
                                <XCircle size={12} /> 已驳回
                              </span>
                            )}
                            {app.status === 'withdrawn' && (
                              <span className="badge code-approvals-pill code-approvals-pill--muted">
                                <Undo2 size={12} /> 已撤回
                              </span>
                            )}
                            {app.provision_status === 'partial_failed' && (
                              <span className="badge badge-danger code-approvals-badge--inline">
                                <AlertTriangle size={12} /> 同步/绑定失败
                              </span>
                            )}
                          </div>
                          {app.approval_comment && (
                            <div className="code-approvals-subtext code-approvals-subtext--mt" title={app.approval_comment}>
                              意见: {app.approval_comment}
                            </div>
                          )}
                        </td>
                        <td className="code-approvals-time-cell">
                          {new Date(app.created_at).toLocaleString('zh-CN', { hour12: false })}
                        </td>
                        <td className="code-approvals-td--right">
                          <div className="code-approvals-row-actions">
                            <button
                              type="button"
                              onClick={() => openDrawer(app)}
                              className="btn btn-primary btn-small code-approvals-view-btn"
                            >
                              <Eye size={14} /> {app.can_review ? '审批' : '查看'}
                            </button>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>

              {approvals.length > 0 && (
                <div className="code-page-pagination">
                  <Pagination totalItems={approvals.length} defaultPageSize={25} />
                </div>
              )}
            </>
          )}
        </div>
      )}

      {/* Unified Right Drawer */}
      <Drawer
        open={!!selectedApproval}
        onClose={closeModal}
        width="768px"
        className="code-approvals-drawer"
        title={selectedApproval ? (
          <div className="code-approvals-drawer-title-wrap">
            <span className="code-approvals-drawer-title">
              单据详情与审批 <span className="code-approvals-drawer-title-id">#{selectedApproval.id}</span>
            </span>
            {selectedApproval.type === 'repo_create' ? (
              <span className="badge badge-info code-approvals-drawer-badge">
                <Server size={13} /> 新建代码仓
              </span>
            ) : selectedApproval.type === 'arch_bind' ? (
              <span className="badge badge-success code-approvals-drawer-badge">
                <Layers size={13} /> 架构绑定
              </span>
            ) : selectedApproval.type === 'archive' ? (
              <span className="badge badge-danger code-approvals-drawer-badge">
                <Archive size={13} /> 归档审批
              </span>
            ) : (
              <span className="badge badge-warning code-approvals-drawer-badge">
                <GitBranch size={13} /> 保护分支
              </span>
            )}
            {selectedApproval.status === 'pending' && <span className="badge badge-warning code-approvals-drawer-badge">待审批</span>}
            {selectedApproval.status === 'approved' && <span className="badge badge-success code-approvals-drawer-badge">已通过</span>}
            {selectedApproval.status === 'rejected' && <span className="badge badge-danger code-approvals-drawer-badge">已驳回</span>}
            {selectedApproval.status === 'withdrawn' && <span className="badge code-approvals-pill code-approvals-pill--muted">已撤回</span>}
          </div>
        ) : undefined}
      >
        {selectedApproval && (
          <>
            <div className="code-approvals-meta-grid">
              <div className="code-approvals-panel">
                <div className="code-approvals-panel-heading">
                  {selectedApproval.type === 'repo_create'
                    ? '代码仓核心元数据'
                    : selectedApproval.type === 'arch_bind'
                      ? '代码仓架构绑定信息'
                      : selectedApproval.type === 'archive'
                        ? '代码仓归档评估与核准证据'
                        : '分支与仓库配置'}
                </div>

                {selectedApproval.type === 'repo_create' ? (
                  <>
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">1. 归属代码组:</span>
                      <span className="code-approvals-kv-value">
                        {selectedApproval.group?.full_path ? (
                          <ExternalRepoLink
                            href={deriveGroupWebUrl(selectedApproval.repo?.http_url, selectedApproval.repo?.ssh_url)}
                            label={selectedApproval.group.full_path}
                            variant="primary"
                            iconSize={12}
                          />
                        ) : '-'}
                      </span>
                    </div>
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">2. 代码仓名称:</span>
                      <span className="code-approvals-kv-repo">
                        <ExternalRepoLink
                          href={normalizeRepoWebUrl(selectedApproval.repo?.http_url, selectedApproval.repo?.ssh_url)}
                          label={selectedApproval.repo_name || '-'}
                          variant="primary"
                          iconSize={12}
                        />
                      </span>
                    </div>
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">3. 默认主分支:</span>
                      <span className="code-approvals-kv-tag code-approvals-kv-tag--branch">
                        {selectedApproval.default_branch || selectedApproval.target_branch || 'master'}
                      </span>
                    </div>
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">4. 同步纳管策略:</span>
                      {selectedApproval.arch_bind_mode === 'exempt' ? (
                        <span className="code-badge code-badge--warning">
                          {selectedApproval.sync_to_bench
                            ? '豁免架构绑定 · 同步纳管至 CodeBench'
                            : '豁免架构绑定 · 不同步 CodeBench'}
                        </span>
                      ) : (
                        <span className="code-badge code-badge--success">
                          强制同步至 CodeBench 并绑定架构元素
                        </span>
                      )}
                    </div>
                  </>
                ) : selectedApproval.type === 'archive' ? (
                  (() => {
                    const ev = parseArchiveEvidence(selectedApproval.archive_evidence)
                    return (
                      <>
                        <div className="code-approvals-kv">
                          <span className="code-approvals-kv-label">1. 归属代码组:</span>
                          <span className="code-approvals-kv-value">
                            {selectedApproval.group?.full_path ? (
                              <ExternalRepoLink
                                href={deriveGroupWebUrl(selectedApproval.repo?.http_url, selectedApproval.repo?.ssh_url)}
                                label={selectedApproval.group.full_path}
                                variant="primary"
                                iconSize={12}
                              />
                            ) : '-'}
                          </span>
                        </div>
                        <div className="code-approvals-kv">
                          <span className="code-approvals-kv-label">2. 目标代码仓:</span>
                          <span className="code-approvals-kv-repo">
                            <ExternalRepoLink
                              href={normalizeRepoWebUrl(selectedApproval.repo?.http_url, selectedApproval.repo?.ssh_url)}
                              label={selectedApproval.repo?.name || selectedApproval.repo_name || `仓库 #${selectedApproval.repo_id}`}
                              variant="primary"
                              iconSize={12}
                            />
                          </span>
                        </div>
                        <div className="code-approvals-kv">
                          <span className="code-approvals-kv-label">3. 四象限评估:</span>
                          <span className="code-approvals-kv-value">
                            {ev?.quadrant_label || ev?.quadrant || '-'} ({ev?.activity_label || ev?.activity_tier || '无活跃快照'})
                          </span>
                        </div>
                        <div className="code-approvals-kv">
                          <span className="code-approvals-kv-label">4. 关联状态:</span>
                          <span className="code-approvals-kv-value">
                            分支 {ev?.branch_count ?? '-'} · 架构 {ev?.arch_bound ? '已绑' : '未绑'} · CI {ev?.ci_connected ? '已接' : '未接'}
                          </span>
                        </div>
                        <div className="code-approvals-kv">
                          <span className="code-approvals-kv-label">5. Owner 确认:</span>
                          <span className="code-approvals-kv-value">
                            {ev?.owner_confirm_mode === 'timeout_30d' ? '静默公告满 30 天兜底确认' : 'Owner 确认归档'}
                            {ev?.owner_confirm_note ? `（${ev.owner_confirm_note}）` : ''}
                          </span>
                        </div>
                      </>
                    )
                  })()
                ) : selectedApproval.type === 'arch_bind' ? (
                  <>
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">1. 归属代码组:</span>
                      <span className="code-approvals-kv-value">
                        {selectedApproval.group?.full_path ? (
                          <ExternalRepoLink
                            href={deriveGroupWebUrl(selectedApproval.repo?.http_url, selectedApproval.repo?.ssh_url)}
                            label={selectedApproval.group.full_path}
                            variant="primary"
                            iconSize={12}
                          />
                        ) : '-'}
                      </span>
                    </div>
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">2. 目标代码仓:</span>
                      <span className="code-approvals-kv-repo">
                        <ExternalRepoLink
                          href={normalizeRepoWebUrl(selectedApproval.repo?.http_url, selectedApproval.repo?.ssh_url)}
                          label={selectedApproval.repo?.name || selectedApproval.repo_name || `仓库 #${selectedApproval.repo_id}`}
                          variant="primary"
                          iconSize={12}
                        />
                      </span>
                    </div>
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">3. 仓库 ID:</span>
                      <span className="code-approvals-kv-value">#{selectedApproval.repo_id || '-'}</span>
                    </div>
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">4. 同步纳管策略:</span>
                      {selectedApproval.arch_bind_mode === 'exempt' ? (
                        <span className="code-badge code-badge--warning">
                          {selectedApproval.sync_to_bench
                            ? '豁免架构绑定 · 同步纳管至 CodeBench'
                            : '豁免架构绑定 · 不同步 CodeBench'}
                        </span>
                      ) : (
                        <span className="code-badge code-badge--success">
                          审批通过后自动纳管至 CodeBench 并绑定架构元素
                        </span>
                      )}
                    </div>
                  </>
                ) : (
                  <>
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">1. 归属代码组:</span>
                      <span className="code-approvals-kv-value">
                        {selectedApproval.group?.full_path ? (
                          <ExternalRepoLink
                            href={deriveGroupWebUrl(selectedApproval.repo?.http_url, selectedApproval.repo?.ssh_url)}
                            label={selectedApproval.group.full_path}
                            variant="primary"
                            iconSize={12}
                          />
                        ) : '-'}
                      </span>
                    </div>
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">2. 目标代码仓:</span>
                      <span className="code-approvals-kv-repo">
                        <ExternalRepoLink
                          href={normalizeRepoWebUrl(selectedApproval.repo?.http_url, selectedApproval.repo?.ssh_url)}
                          label={selectedApproval.repo?.name || selectedApproval.repo_name || '代码仓'}
                          variant="primary"
                          iconSize={12}
                        />
                      </span>
                    </div>
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">3. 目标保护分支:</span>
                      <span className="code-approvals-kv-tag code-approvals-kv-tag--branch">
                        {selectedApproval.target_branch}
                      </span>
                    </div>
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">   来源基准分支:</span>
                      <span className="code-approvals-kv-tag code-approvals-kv-tag--base">
                        {selectedApproval.base_branch || 'master'}
                      </span>
                    </div>
                  </>
                )}
              </div>

              <div className="code-approvals-panel">
                <div className="code-approvals-panel-heading">
                  申请人、责任人及归属组织
                </div>

                <div className="code-approvals-kv--top">
                  <span className="code-approvals-kv-label">申请人:</span>
                  <span className="code-approvals-kv-value">
                    {selectedApproval.applicant?.name || `User #${selectedApproval.applicant_id}`}
                    {selectedApproval.applicant?.username ? ` (工号: ${selectedApproval.applicant.username})` : ''}
                  </span>
                </div>

                {(selectedApproval.type === 'repo_create' || selectedApproval.type === 'arch_bind' || selectedApproval.type === 'archive') && selectedApproval.owner && (
                  <div className="code-approvals-kv--top">
                    <span className="code-approvals-kv-label">仓库责任人:</span>
                    <span className="code-approvals-kv-value">
                      {selectedApproval.owner.name || selectedApproval.owner.username}
                      {selectedApproval.owner.username ? ` (工号: ${selectedApproval.owner.username})` : ''}
                    </span>
                  </div>
                )}

                {selectedApproval.department && (
                  <div className="code-approvals-kv--top">
                    <span className="code-approvals-kv-label">归属部门:</span>
                    <span>{getDepartmentDisplayPath(selectedApproval.department)}</span>
                  </div>
                )}

                {selectedApproval.subsystem && (
                  <div className="code-approvals-kv--top">
                    <span className="code-approvals-kv-label">归属子系统:</span>
                    <span>
                      {selectedApproval.subsystem.parent
                        ? `${selectedApproval.subsystem.parent.name_cn || selectedApproval.subsystem.parent.name} / `
                        : ''}
                      {selectedApproval.subsystem.name_cn || selectedApproval.subsystem.name || selectedApproval.subsystem.identifier}
                    </span>
                  </div>
                )}

                <div className="code-approvals-kv--top">
                  <span className="code-approvals-kv-label">提交申请时间:</span>
                  <span>{new Date(selectedApproval.created_at).toLocaleString('zh-CN', { hour12: false })}</span>
                </div>
              </div>
            </div>

            {/* 架构元素绑定或豁免说明面板 */}
            {(selectedApproval.type === 'repo_create' || selectedApproval.type === 'arch_bind') && (
              <div className="code-approvals-panel">
                <div className="code-approvals-panel-heading code-approvals-panel-heading--tight">
                  {selectedApproval.arch_bind_mode === 'exempt' ? '公共/工具/验证仓豁免绑定说明' : '架构元素绑定信息'}
                </div>
                {selectedApproval.arch_bind_mode === 'exempt' ? (
                  <div className="code-approvals-reason-box">
                    <strong>豁免理由：</strong>{selectedApproval.exempt_reason || '（未填写）'}
                    <div className="code-approvals-subtext code-approvals-subtext--mt">
                      仓库标签：{selectedApproval.tags || '-'}（
                      {selectedApproval.sync_to_bench
                        ? '审核通过后免除架构绑定，并同步纳管至 CodeBench 共享台账'
                        : '审核通过后免除架构绑定，不同步至 CodeBench'}
                      ）
                    </div>
                  </div>
                ) : selectedApproval.arch_bind_mode === 'existing' &&
                Array.isArray(selectedApproval.arch_bindings) &&
                selectedApproval.arch_bindings.length > 0 ? (
                  <div className="code-approvals-arch-table-wrap">
                    <table className="code-approvals-arch-table">
                      <thead>
                        <tr>
                          <th>架构元素</th>
                          <th>类型</th>
                          <th>所属路径</th>
                          <th>代码子目录</th>
                        </tr>
                      </thead>
                      <tbody>
                        {selectedApproval.arch_bindings.map((b, idx) => (
                          <tr key={`${b.element_id}-${idx}`}>
                            <td>
                              <div className="code-approvals-arch-cell-name">
                                <span className="code-approvals-arch-name-main">
                                  {b.name_cn || b.identifier || `节点 #${b.element_id}`}
                                </span>
                                {b.identifier && (
                                  <span className="code-approvals-arch-code">{b.identifier}</span>
                                )}
                              </div>
                            </td>
                            <td>
                              {b.type ? (
                                <span className="code-approvals-pill code-approvals-pill--branch">
                                  {b.type === 'group' ? '功能组' : '功能模块'}
                                </span>
                              ) : (
                                '—'
                              )}
                            </td>
                            <td className="code-approvals-arch-path-cell" title={b.path_snapshot || ''}>
                              {b.path_snapshot || '—'}
                            </td>
                            <td>
                              <span className="code-approvals-arch-code">{b.subdirectory || '—'}</span>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                ) : (
                  <div className="code-approvals-subtext">历史单据（未登记架构元素绑定明细）</div>
                )}

                {selectedApproval.status === 'approved' && (
                  <div className="code-approvals-provision-box">
                    <div className="code-approvals-provision-row">
                      <span>落地状态:</span>
                      {selectedApproval.provision_status === 'partial_failed' ? (
                        <span className="badge badge-danger code-approvals-badge--inline">
                          <AlertTriangle size={12} />{' '}
                          {selectedApproval.type === 'arch_bind'
                            ? '审批已通过，CodeBench 同步/绑定失败'
                            : '仓库已建，CodeBench 同步/绑定失败'}
                        </span>
                      ) : (
                        <span className="badge badge-success code-approvals-badge--inline">
                          <CheckCircle2 size={12} />{' '}
                          {selectedApproval.type === 'arch_bind'
                            ? selectedApproval.arch_bind_mode === 'exempt'
                              ? selectedApproval.sync_to_bench
                                ? '已完成豁免打标与 CodeBench 自动纳管'
                                : '已完成豁免打标（未纳管 CodeBench）'
                              : '已完成架构绑定与 CodeBench 自动纳管'
                            : selectedApproval.arch_bind_mode === 'exempt'
                              ? selectedApproval.sync_to_bench
                                ? '已完成远端建仓与 CodeBench 自动纳管（豁免架构绑定）'
                                : '已完成远端建仓（豁免架构绑定，未纳管 CodeBench）'
                              : '已完成远端建仓与架构绑定'}
                        </span>
                      )}
                      {selectedApproval.bench_repo_id && (
                        <span className="code-approvals-subtext">
                          CodeBench 仓库 #{selectedApproval.bench_repo_id}
                        </span>
                      )}
                    </div>

                    {selectedApproval.provision_error && (
                      <div className="code-approvals-provision-error">
                        失败详情: {selectedApproval.provision_error}
                      </div>
                    )}

                    {selectedApproval.can_retry_provision && (
                      <div className="code-approvals-provision-actions">
                        <button
                          type="button"
                          disabled={isProcessing}
                          onClick={() => handleRetryProvision(selectedApproval)}
                          className="btn btn-primary btn-small"
                        >
                          <RotateCcw size={13} /> {isProcessing ? '正在重试...' : '重试同步与架构绑定'}
                        </button>
                      </div>
                    )}
                  </div>
                )}
              </div>
            )}

            {/* 归档审批落地状态（含部分失败重试） */}
            {selectedApproval.type === 'archive' && selectedApproval.status === 'approved' && (
              <div className="code-approvals-panel">
                <div className="code-approvals-provision-box">
                  <div className="code-approvals-provision-row">
                    <span>归档联动状态:</span>
                    {selectedApproval.provision_status === 'partial_failed' ? (
                      <span className="badge badge-danger code-approvals-badge--inline">
                        <AlertTriangle size={12} /> 平台已软归档，远端/台账联动部分失败
                      </span>
                    ) : (
                      <span className="badge badge-success code-approvals-badge--inline">
                        <CheckCircle2 size={12} /> 已完成平台软归档与联动停用
                      </span>
                    )}
                  </div>
                  {selectedApproval.provision_error && (
                    <div className="code-approvals-provision-error">
                      失败详情: {selectedApproval.provision_error}
                    </div>
                  )}
                  {selectedApproval.can_retry_provision && (
                    <div className="code-approvals-provision-actions">
                      <button
                        type="button"
                        disabled={isProcessing}
                        onClick={() => handleRetryProvision(selectedApproval)}
                        className="btn btn-primary btn-small"
                      >
                        <RotateCcw size={13} /> {isProcessing ? '正在重试...' : '重试归档同步联动'}
                      </button>
                    </div>
                  )}
                </div>
              </div>
            )}

            {/* 拓展配置 */}
            {selectedApproval.type === 'repo_create' && (selectedApproval.language || selectedApproval.machine_type || selectedApproval.tags) && (
              <div className="code-approvals-panel">
                <div className="code-approvals-panel-heading code-approvals-panel-heading--tight">
                  环境与构架拓展元数据
                </div>
                <div className="code-approvals-ext-grid">
                  <div className="code-approvals-kv">
                    <span className="code-approvals-kv-label">编程语言:</span>
                    <span className="code-approvals-kv-tag code-approvals-kv-tag--lang">
                      {selectedApproval.language || '-'}
                    </span>
                  </div>

                  <div className="code-approvals-kv">
                    <span className="code-approvals-kv-label">编译机型:</span>
                    <span className="code-approvals-kv-tag code-approvals-kv-tag--machine">
                      {selectedApproval.machine_type || '-'}
                    </span>
                  </div>

                  <div className="code-approvals-kv code-approvals-ext-tags">
                    <span className="code-approvals-kv-label">仓库标签:</span>
                    <span className="code-approvals-kv-value">
                      {selectedApproval.tags || '-'}
                    </span>
                  </div>
                </div>
              </div>
            )}

            {/* 申请原因说明 */}
            <div className="code-approvals-panel code-approvals-reason-panel">
              <div className="code-approvals-panel-heading code-approvals-panel-heading--mb">
                申请原因说明
              </div>
              <div className="code-approvals-reason-box">
                {selectedApproval.reason || '无申请原因说明'}
              </div>
            </div>

            {/* 历史处理记录 */}
            {(selectedApproval.approver || selectedApproval.approval_comment || selectedApproval.status !== 'pending') && (
              <div className="code-approvals-panel code-approvals-history-panel">
                <div className="code-approvals-panel-heading code-approvals-panel-heading--sm">
                  审批处理结果
                </div>
                {selectedApproval.approver && (
                  <div className="code-approvals-kv--top">
                    <span className="code-approvals-kv-label">审批核准人:</span>
                    <span className="code-approvals-kv-value">
                      {selectedApproval.approver.name || selectedApproval.approver.username}
                      {selectedApproval.approver.username ? ` (工号: ${selectedApproval.approver.username})` : ''}
                    </span>
                  </div>
                )}
                {selectedApproval.approval_comment && (
                  <div className="code-approvals-history-comment-wrap">
                    <span className="code-approvals-history-comment-label">审批意见 / 驳回理由:</span>
                    <div className="code-approvals-history-comment-box">
                      {selectedApproval.approval_comment}
                    </div>
                  </div>
                )}
              </div>
            )}

            {/* 申请人撤回 / 重提动作条 */}
            {(selectedApproval.can_withdraw ||
              ((selectedApproval.status === 'rejected' || selectedApproval.status === 'withdrawn') &&
                (selectedApproval.type === 'repo_create' ||
                  (selectedApproval.type === 'arch_bind' && !!selectedApproval.repo_id)))) && (
              <div className="code-approvals-applicant-actions">
                {selectedApproval.can_withdraw && (
                  <button
                    type="button"
                    disabled={isProcessing}
                    onClick={() => handleWithdraw(selectedApproval)}
                    className="btn btn-danger btn-small"
                  >
                    <Undo2 size={14} /> 撤回申请
                  </button>
                )}
                {(selectedApproval.status === 'rejected' || selectedApproval.status === 'withdrawn') &&
                  selectedApproval.type === 'repo_create' && (
                    <button
                      type="button"
                      onClick={() => handleResubmit(selectedApproval)}
                      className="btn btn-primary btn-small"
                    >
                      <RotateCcw size={14} /> 基于此单修改重提
                    </button>
                  )}
                {(selectedApproval.status === 'rejected' || selectedApproval.status === 'withdrawn') &&
                  selectedApproval.type === 'arch_bind' &&
                  selectedApproval.repo_id && (
                    <button
                      type="button"
                      onClick={() => handleResubmit(selectedApproval)}
                      className="btn btn-primary btn-small"
                    >
                      <RotateCcw size={14} /> 前往该仓重新申请
                    </button>
                  )}
              </div>
            )}

            {/* 在线审批决议控制台：仅当后端判定当前用户拥有该单审核权时展示 */}
            {selectedApproval.can_review ? (
              <div className="code-approvals-decision-panel">
                <div className="code-approvals-decision-header">
                  <span className="code-approvals-decision-title">
                    <FileText size={16} className="code-approvals-decision-title-icon" /> 审批决议控制台
                  </span>
                  <span
                    className={`code-approvals-decision-hint ${
                      decisionAction
                        ? 'code-approvals-decision-hint--selected'
                        : 'code-approvals-decision-hint--prompt'
                    }`}
                  >
                    {decisionAction === 'approve' ? '已点选：核准通过' : decisionAction === 'reject' ? '已点选：驳回申请' : '请点击下方单选框选择决议动作'}
                  </span>
                </div>

                <div className="code-approvals-radio-row">
                  <label
                    onClick={() => setDecisionAction('approve')}
                    className={`code-approvals-radio-card ${
                      decisionAction === 'approve' ? 'code-approvals-radio-card--approve-active' : ''
                    }`}
                  >
                    <div className="code-approvals-radio-circle">
                      {decisionAction === 'approve' && <div className="code-approvals-radio-dot" />}
                    </div>
                    <input
                      type="radio"
                      name="approvalDecision"
                      checked={decisionAction === 'approve'}
                      onChange={() => setDecisionAction('approve')}
                      className="code-approvals-radio-input"
                    />
                    <div className="code-approvals-radio-content">
                      <CheckCircle2 size={16} className="code-approvals-radio-icon" />
                      <span>核准通过 (Approve)</span>
                    </div>
                  </label>

                  <label
                    onClick={() => setDecisionAction('reject')}
                    className={`code-approvals-radio-card ${
                      decisionAction === 'reject' ? 'code-approvals-radio-card--reject-active' : ''
                    }`}
                  >
                    <div className="code-approvals-radio-circle">
                      {decisionAction === 'reject' && <div className="code-approvals-radio-dot" />}
                    </div>
                    <input
                      type="radio"
                      name="approvalDecision"
                      checked={decisionAction === 'reject'}
                      onChange={() => setDecisionAction('reject')}
                      className="code-approvals-radio-input"
                    />
                    <div className="code-approvals-radio-content">
                      <XCircle size={16} className="code-approvals-radio-icon" />
                      <span>驳回申请 (Reject)</span>
                    </div>
                  </label>
                </div>

                <div className="code-approvals-comment-area">
                  <textarea
                    className="code-textarea code-approvals-textarea"
                    placeholder={
                      decisionAction === 'approve'
                        ? '可选填写通过说明与备注...'
                        : decisionAction === 'reject'
                        ? '必须填写具体的驳回原因说明... *'
                        : '请先点击上方【核准通过】或【驳回申请】按钮选择决议动作...'
                    }
                    value={comment}
                    onChange={e => setComment(e.target.value)}
                  />

                  <div className="code-approvals-submit-row">
                    {decisionAction === 'reject' && !comment.trim() && (
                      <span className="code-approvals-reject-warning">驳回必须填写原因说明</span>
                    )}

                    <button
                      type="button"
                      onClick={() => decisionAction && handleActionSubmit(decisionAction)}
                      disabled={!decisionAction || isProcessing || (decisionAction === 'reject' && !comment.trim())}
                      className={`btn ${
                        decisionAction === 'reject'
                          ? 'btn-danger'
                          : decisionAction === 'approve'
                          ? 'btn-success'
                          : 'btn-secondary'
                      } code-approvals-submit-btn`}
                    >
                      {isProcessing
                        ? '正在处理中...'
                        : decisionAction === 'approve'
                        ? '确认核准通过'
                        : decisionAction === 'reject'
                        ? '确认驳回申请'
                        : '请先选择决议动作'}
                    </button>
                  </div>
                </div>
              </div>
            ) : (
              selectedApproval.status === 'pending' && (
                <div className="code-approvals-readonly-notice">
                  <ShieldCheck size={15} />
                  <span>
                    {selectedApproval.can_withdraw
                      ? '本人提交的申请单不允许自审，请等待具备对应作用域的审核人员处理。'
                      : '当前账号不在该审批单的独立审核人员名单或审核作用域内，仅支持查看单据详情。'}
                  </span>
                </div>
              )
            )}
          </>
        )}
      </Drawer>
    </div>
  )
}
