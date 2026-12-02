import React, { useState, useEffect, useMemo } from 'react'
import { Pagination, usePagination, Drawer, getDepartmentDisplayPath, useToast } from '@code/common'
import { FileText, CheckCircle2, XCircle, Clock, RefreshCw, Server, GitBranch, Eye } from 'lucide-react'
import { ManagedRepoApproval } from '../types'
import { getErrorMessage, listManagedApprovals, reviewManagedApproval } from '../api'
import './ManagedApprovals.css'

type ApprovalStatusFilter = 'pending' | 'approved' | 'rejected' | 'all'
type ApprovalTypeFilter = 'repo_create' | 'protected_branch' | 'batch_branch' | 'all'

interface ManagedApprovalsProps {
  isAdmin?: boolean
  apiBase: string
  token: string
}

export const ManagedApprovals: React.FC<ManagedApprovalsProps> = ({ isAdmin = true, apiBase, token }) => {
  const { showToast } = useToast()

  const [approvals, setApprovals] = useState<ManagedRepoApproval[]>([])
  const [statusFilter, setStatusFilter] = useState<ApprovalStatusFilter>('pending')
  const [typeFilter, setTypeFilter] = useState<ApprovalTypeFilter>('all')
  const [loading, setLoading] = useState(false)

  // Pagination states
  const { page: currentPage, pageSize, setPage: setCurrentPage } = usePagination({ defaultPageSize: 25 })

  // Consolidated modal state
  const [selectedApproval, setSelectedApproval] = useState<ManagedRepoApproval | null>(null)
  const [decisionAction, setDecisionAction] = useState<'approve' | 'reject' | null>(null)
  const [comment, setComment] = useState('')
  const [isProcessing, setIsProcessing] = useState(false)

  const fetchApprovals = async () => {
    setLoading(true)
    try {
      const data = await listManagedApprovals(
        { status: statusFilter, type: typeFilter },
        { apiBase, token },
      )
      setApprovals(Array.isArray(data) ? data : [])
    } catch (err) {
      console.error('Failed to fetch approvals:', err)
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    setCurrentPage(1)
    fetchApprovals()
  }, [apiBase, token, statusFilter, typeFilter])

  // Pagination slice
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
      await reviewManagedApproval(selectedApproval.id, targetAction, comment.trim(), { apiBase, token })
      showToast(targetAction === 'approve' ? '已核准通过，自动触发物理创建' : '已成功驳回申请单', 'success')
      closeModal()
      fetchApprovals()
    } catch (err) {
      showToast(`操作失败: ${getErrorMessage(err, '未知错误')}`, 'error')
    } finally {
      setIsProcessing(false)
    }
  }

  return (
    <div className="code-approvals">
      {/* Header Banner */}
      <div className="glass-card code-approvals-card">
        <div className="code-approvals-header">
          <div className="code-approvals-header-icon">
            <FileText size={22} />
          </div>
          <div>
            <h2 className="code-approvals-title">审批管理中心</h2>
            <p className="code-approvals-subtitle">
              提供代码仓与保护分支双轨审批机制。普通用户提单、管理员核准通过后自动触发后端远程建仓/建分支与 Webhook 注册。
            </p>
          </div>
        </div>
      </div>

      {/* Filter & List Card */}
      <div className="glass-card code-approvals-card">
        <div className="code-approvals-toolbar">
          <div className="code-approvals-filters">
            <span className="code-approvals-filter-label">单据状态:</span>
            <select
              className="input code-approvals-select--status"
              value={statusFilter}
              onChange={e => setStatusFilter(e.target.value as ApprovalStatusFilter)}
            >
              <option value="pending">待审批 (Pending)</option>
              <option value="approved">已通过 (Approved)</option>
              <option value="rejected">已驳回 (Rejected)</option>
              <option value="all">全部状态</option>
            </select>

            <span className="code-approvals-filter-label code-approvals-filter-label--spaced">类型:</span>
            <select
              className="input code-approvals-select--type"
              value={typeFilter}
              onChange={e => setTypeFilter(e.target.value as ApprovalTypeFilter)}
            >
              <option value="all">全部类型</option>
              <option value="repo_create">新建代码仓申请</option>
              <option value="protected_branch">保护分支申请</option>
            </select>
          </div>

          <button onClick={fetchApprovals} className="btn btn-secondary btn-small code-approvals-refresh-btn">
            <RefreshCw size={14} className={loading ? 'animate-spin' : ''} /> 刷新
          </button>
        </div>

        {/* Approvals Table */}
        {approvals.length === 0 ? (
          <div className="code-approvals-empty">
            <FileText size={32} className="code-approvals-empty-icon" />
            <p className="code-approvals-empty-text">暂无相关审批单据记录</p>
          </div>
        ) : (
          <>
            <div className="code-approvals-table-wrap">
              <table className="table code-approvals-table">
                <thead>
                  <tr>
                    <th>单据 ID</th>
                    <th>类型</th>
                    <th>目标名称 / 描述</th>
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
                        ) : (
                          <span className="badge badge-warning code-approvals-badge--inline">
                            <GitBranch size={12} /> 保护分支
                          </span>
                        )}
                      </td>
                      <td>
                        <div className="code-approvals-target-row">
                          <span>{app.type === 'repo_create' ? app.repo_name : `${app.repo?.name || '仓库'} (${app.target_branch})`}</span>
                          {app.type === 'repo_create' && (app.default_branch || app.target_branch) && (
                            <span className="badge code-approvals-pill code-approvals-pill--branch">
                              默认分支: {app.default_branch || app.target_branch || 'master'}
                            </span>
                          )}
                          {app.type === 'repo_create' && (
                            <span
                              className={`code-badge code-approvals-badge--sm ${app.sync_to_bench !== false ? 'code-badge--success' : 'code-badge--muted'}`}
                            >
                              {app.sync_to_bench !== false ? '自动纳管 Bench' : '仅本地管控'}
                            </span>
                          )}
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
                        {app.group && (
                          <div className="code-approvals-subtext code-approvals-subtext--mt">
                            归属组: {app.group.full_path} {app.owner ? ` | 责任人: ${app.owner.name || app.owner.username}${app.owner.username ? ` (工号: ${app.owner.username})` : ''}` : ''}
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
                        {app.status === 'pending' && (
                          <span className="badge badge-warning code-approvals-badge--inline">
                            <Clock size={12} /> 待审批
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
                            onClick={() => openDrawer(app)}
                            className="btn btn-primary btn-small code-approvals-view-btn"
                          >
                            <Eye size={14} /> 查看 / 审批
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            {/* Pagination Controls */}
            {approvals.length > 0 && (
              <div className="code-approvals-pagination">
                <Pagination totalItems={approvals.length} defaultPageSize={25} />
              </div>
            )}
          </>
        )}
      </div>

      {/* Unified Right Drawer (768px Width, Balanced Vertical Layout & Larger Fonts) */}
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
            ) : (
              <span className="badge badge-warning code-approvals-drawer-badge">
                <GitBranch size={13} /> 保护分支
              </span>
            )}
            {selectedApproval.status === 'pending' && <span className="badge badge-warning code-approvals-drawer-badge">待审批</span>}
            {selectedApproval.status === 'approved' && <span className="badge badge-success code-approvals-drawer-badge">已通过</span>}
            {selectedApproval.status === 'rejected' && <span className="badge badge-danger code-approvals-drawer-badge">已驳回</span>}
          </div>
        ) : undefined}
      >
        {selectedApproval && (
          <>
            {/* Grid Layout Section 1: 核心元数据 (顺次：组 -> 名称 -> 分支) & 人员 */}
            <div className="code-approvals-meta-grid">
              {/* 核心参数 (严格按【组 ➔ 名称 ➔ 分支】从上到下排列) */}
              <div className="code-approvals-panel">
                <div className="code-approvals-panel-heading">
                  {selectedApproval.type === 'repo_create' ? '代码仓核心元数据' : '分支与仓库配置'}
                </div>

                {selectedApproval.type === 'repo_create' ? (
                  <>
                    {/* 1. 归属代码组 */}
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">1. 归属代码组:</span>
                      <span className="code-approvals-kv-value">{selectedApproval.group?.full_path || '-'}</span>
                    </div>

                    {/* 2. 拟建代码仓名称 */}
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">2. 代码仓名称:</span>
                      <span className="code-approvals-kv-repo">{selectedApproval.repo_name}</span>
                    </div>

                    {/* 3. 默认主分支 */}
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">3. 默认主分支:</span>
                      <span className="code-approvals-kv-tag code-approvals-kv-tag--branch">
                        {selectedApproval.default_branch || selectedApproval.target_branch || 'master'}
                      </span>
                    </div>

                    {/* 4. 同步纳管策略 */}
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">4. 同步纳管至 CodeBench:</span>
                      <span className={`code-badge ${selectedApproval.sync_to_bench !== false ? 'code-badge--success' : 'code-badge--muted'}`}>
                        {selectedApproval.sync_to_bench !== false ? '核准后自动同步纳管' : '暂不纳管（仅本地管控）'}
                      </span>
                    </div>
                  </>
                ) : (
                  <>
                    {/* 1. 归属代码组 */}
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">1. 归属代码组:</span>
                      <span className="code-approvals-kv-value">{selectedApproval.group?.full_path || '-'}</span>
                    </div>

                    {/* 2. 目标代码仓名称 */}
                    <div className="code-approvals-kv">
                      <span className="code-approvals-kv-label">2. 目标代码仓:</span>
                      <span className="code-approvals-kv-repo">{selectedApproval.repo?.name || '代码仓'}</span>
                    </div>

                    {/* 3. 目标保护分支 & 基准来源分支 */}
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

              {/* 人员与组织架构 (工号标识展示) */}
              <div className="code-approvals-panel">
                <div className="code-approvals-panel-heading">
                  申请人及责任人 (员工工号)
                </div>

                <div className="code-approvals-kv--top">
                  <span className="code-approvals-kv-label">申请人:</span>
                  <span className="code-approvals-kv-value">
                    {selectedApproval.applicant?.name || `User #${selectedApproval.applicant_id}`}
                    {selectedApproval.applicant?.username ? ` (工号: ${selectedApproval.applicant.username})` : ''}
                  </span>
                </div>

                {selectedApproval.type === 'repo_create' && selectedApproval.owner && (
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

                <div className="code-approvals-kv--top">
                  <span className="code-approvals-kv-label">提交申请时间:</span>
                  <span>{new Date(selectedApproval.created_at).toLocaleString('zh-CN', { hour12: false })}</span>
                </div>
              </div>
            </div>

            {/* Section 2: 拓展配置 (编程语言、编译机型、仓库标签整行) */}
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

                  {/* 仓库标签：跨全列整行布局 */}
                  <div className="code-approvals-kv code-approvals-ext-tags">
                    <span className="code-approvals-kv-label">仓库标签:</span>
                    <span className="code-approvals-kv-value">
                      {selectedApproval.tags || '-'}
                    </span>
                  </div>
                </div>
              </div>
            )}

            {/* Section 3: 申请原因说明 (透明通透底色 & 弹性填充剩余空间) */}
            <div className="code-approvals-panel code-approvals-reason-panel">
              <div className="code-approvals-panel-heading code-approvals-panel-heading--mb">
                申请原因说明
              </div>
              <div className="code-approvals-reason-box">
                {selectedApproval.reason || '无申请原因说明'}
              </div>
            </div>

            {/* Section 4: 历史处理记录 */}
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

            {/* Section 5: 在线审批决议控制台 (支持亮色/暗色双主题高对比度显示) */}
            {isAdmin && selectedApproval.status === 'pending' && (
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
                    {decisionAction === 'approve' ? '已点选：核准通过' : decisionAction === 'reject' ? '已点选：驳回申请' : '👉 请点击下方单选框选择决议动作'}
                  </span>
                </div>

                {/* 决议动作 Radio 单选选项卡片 (完美兼容 Light / Dark 主题) */}
                <div className="code-approvals-radio-row">
                  {/* 单选框 1: 核准通过 */}
                  <label
                    onClick={() => setDecisionAction('approve')}
                    className={`code-approvals-radio-card ${
                      decisionAction === 'approve' ? 'code-approvals-radio-card--approve-active' : ''
                    }`}
                  >
                    <div className="code-approvals-radio-circle">
                      {decisionAction === 'approve' && (
                        <div className="code-approvals-radio-dot" />
                      )}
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

                  {/* 单选框 2: 驳回申请 */}
                  <label
                    onClick={() => setDecisionAction('reject')}
                    className={`code-approvals-radio-card ${
                      decisionAction === 'reject' ? 'code-approvals-radio-card--reject-active' : ''
                    }`}
                  >
                    <div className="code-approvals-radio-circle">
                      {decisionAction === 'reject' && (
                        <div className="code-approvals-radio-dot" />
                      )}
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

                {/* 审批意见文本框 & 严格按需可用的提交按钮 */}
                <div className="code-approvals-comment-area">
                  <textarea
                    className="input code-approvals-textarea"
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
            )}
          </>
        )}
      </Drawer>
    </div>
  )
}
