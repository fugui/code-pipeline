import React, { useCallback, useEffect, useState } from 'react'
import { Drawer, MemberSearchSelect, useConfirm, useToast } from '@code/common'
import { Edit3, FileText, Plus, RefreshCw, ShieldCheck, Trash2, UserCheck, UserX } from 'lucide-react'
import type {
  ApprovalReviewer,
  ManagedGroup,
  ProductOption,
  Subsystem,
} from '../../types'
import {
  createApprovalReviewer,
  createAuthFetch,
  deleteApprovalReviewer,
  getErrorMessage,
  getSystemOptions,
  listApprovalReviewers,
  listManagedGroups,
  resolveApiUrl,
  updateApprovalReviewer,
} from '../../api'

interface ReviewerConfigPanelProps {
  apiBase: string
  token: string
  onChanged?: () => void
}

const APPROVAL_TYPE_LABELS: Record<string, string> = {
  all: '全部类型',
  repo_create: '仅新建代码仓',
  protected_branch: '仅保护分支',
}

const SCOPE_TYPE_LABELS: Record<string, string> = {
  global: '全局范围',
  product: '按产品/系统',
  subsystem: '按子系统',
  managed_group: '按被管代码组',
}

const APPROVAL_TYPE_OPTIONS: Array<{
  value: 'all' | 'repo_create' | 'protected_branch'
  title: string
  desc: string
}> = [
  { value: 'all', title: '全部类型', desc: '新建仓 + 保护分支' },
  { value: 'repo_create', title: '仅新建代码仓', desc: '新建仓库申请' },
  { value: 'protected_branch', title: '仅保护分支', desc: '保护分支申请' },
]

const SCOPE_TYPE_OPTIONS: Array<{
  value: 'global' | 'product' | 'subsystem' | 'managed_group'
  title: string
  desc: string
}> = [
  { value: 'global', title: '全局范围', desc: '审核所有产品与代码组' },
  { value: 'product', title: '按产品 / 系统', desc: '限定指定产品或系统' },
  { value: 'subsystem', title: '按子系统', desc: '限定指定子系统维度' },
  { value: 'managed_group', title: '按被管代码组', desc: '限定指定代码组范围' },
]

function getUserInitial(name?: string, username?: string): string {
  const raw = (name || username || '?').trim()
  return raw ? raw.charAt(0).toUpperCase() : '?'
}

export const ReviewerConfigPanel: React.FC<ReviewerConfigPanelProps> = ({
  apiBase,
  token,
  onChanged,
}) => {
  const { showToast } = useToast()
  const confirmDialog = useConfirm()

  const [reviewers, setReviewers] = useState<ApprovalReviewer[]>([])
  const [products, setProducts] = useState<ProductOption[]>([])
  const [subsystems, setSubsystems] = useState<Subsystem[]>([])
  const [groups, setGroups] = useState<ManagedGroup[]>([])
  const [loading, setLoading] = useState(false)

  const [drawerOpen, setDrawerOpen] = useState(false)
  const [editingItem, setEditingItem] = useState<ApprovalReviewer | null>(null)
  const [formUserID, setFormUserID] = useState<number | ''>('')
  const [formApprovalType, setFormApprovalType] = useState<'all' | 'repo_create' | 'protected_branch'>('all')
  const [formScopeType, setFormScopeType] = useState<'global' | 'product' | 'subsystem' | 'managed_group'>('global')
  const [formScopeID, setFormScopeID] = useState<number | ''>('')
  const [formIsActive, setFormIsActive] = useState(true)
  const [formRemark, setFormRemark] = useState('')
  const [submitting, setSubmitting] = useState(false)

  const authFetch = useCallback(
    (url: string, options: RequestInit = {}) => createAuthFetch(token)(url, options),
    [token],
  )

  const loadData = useCallback(async () => {
    setLoading(true)
    try {
      const [revList, optRes, grpList] = await Promise.all([
        listApprovalReviewers({}, { apiBase, token }),
        getSystemOptions({ apiBase, token }),
        listManagedGroups({ apiBase, token }),
      ])
      setReviewers(Array.isArray(revList) ? revList : [])
      setProducts(Array.isArray(optRes.products) ? optRes.products : [])
      setSubsystems(Array.isArray(optRes.subsystems) ? optRes.subsystems : [])
      setGroups(Array.isArray(grpList) ? grpList : [])
    } catch (err) {
      showToast(`加载审核人员配置失败: ${getErrorMessage(err)}`, 'error')
    } finally {
      setLoading(false)
    }
  }, [apiBase, token, showToast])

  useEffect(() => {
    loadData()
  }, [loadData])

  const openCreateDrawer = () => {
    setEditingItem(null)
    setFormUserID('')
    setFormApprovalType('all')
    setFormScopeType('global')
    setFormScopeID('')
    setFormIsActive(true)
    setFormRemark('')
    setDrawerOpen(true)
  }

  const openEditDrawer = (item: ApprovalReviewer) => {
    setEditingItem(item)
    setFormUserID(item.user_id)
    setFormApprovalType(item.approval_type)
    setFormScopeType(item.scope_type)
    setFormScopeID(item.scope_id || '')
    setFormIsActive(item.is_active)
    setFormRemark(item.remark || '')
    setDrawerOpen(true)
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!editingItem && !formUserID) {
      showToast('请选择审核人员账号', 'error')
      return
    }
    if (formScopeType !== 'global' && !formScopeID) {
      showToast('非全局作用域必须选择具体范围对象', 'error')
      return
    }

    setSubmitting(true)
    try {
      if (editingItem) {
        await updateApprovalReviewer(
          editingItem.id,
          {
            approval_type: formApprovalType,
            scope_type: formScopeType,
            scope_id: formScopeType === 'global' ? 0 : Number(formScopeID),
            is_active: formIsActive,
            remark: formRemark.trim(),
          },
          { apiBase, token },
        )
        showToast('审核人员配置已更新', 'success')
      } else {
        await createApprovalReviewer(
          {
            user_id: Number(formUserID),
            approval_type: formApprovalType,
            scope_type: formScopeType,
            scope_id: formScopeType === 'global' ? 0 : Number(formScopeID),
            is_active: formIsActive,
            remark: formRemark.trim(),
          },
          { apiBase, token },
        )
        showToast('已新增审核人员配置', 'success')
      }
      setDrawerOpen(false)
      await loadData()
      onChanged?.()
    } catch (err) {
      showToast(`保存失败: ${getErrorMessage(err)}`, 'error')
    } finally {
      setSubmitting(false)
    }
  }

  const handleToggleActive = async (item: ApprovalReviewer) => {
    try {
      await updateApprovalReviewer(
        item.id,
        { is_active: !item.is_active },
        { apiBase, token },
      )
      showToast(item.is_active ? '已停用该审核人规则' : '已启用该审核人规则', 'success')
      await loadData()
      onChanged?.()
    } catch (err) {
      showToast(`切换状态失败: ${getErrorMessage(err)}`, 'error')
    }
  }

  const handleDelete = async (item: ApprovalReviewer) => {
    const userLabel = item.user?.name || item.user?.username || `#${item.user_id}`
    const ok = await confirmDialog({
      title: '移除审核人员',
      content: `确定要移除审核人「${userLabel}」的 [${SCOPE_TYPE_LABELS[item.scope_type] || item.scope_type}] 审核配置吗？`,
      type: 'danger',
      confirmText: '确认移除',
    })
    if (!ok) return

    try {
      await deleteApprovalReviewer(item.id, { apiBase, token })
      showToast('审核人员配置已删除', 'success')
      await loadData()
      onChanged?.()
    } catch (err) {
      showToast(`删除失败: ${getErrorMessage(err)}`, 'error')
    }
  }

  return (
    <div className="glass-card code-approvals-card code-approvals-main-card">
      <div className="code-approvals-toolbar">
        <div className="code-approvals-reviewer-intro">
          <ShieldCheck size={17} className="code-approvals-reviewer-intro-icon" />
          <span>
            独立审核人名单与管理员角色（<code>pipeline_admin</code>）解耦；未列入名单的管理员不可审批申请单，且所有账号均禁止审批本人发起的单据。
          </span>
        </div>

        <div className="code-approvals-toolbar-actions">
          <button type="button" onClick={loadData} className="btn btn-secondary code-approvals-toolbar-btn">
            <RefreshCw size={15} className={loading ? 'animate-spin' : ''} /> 刷新
          </button>
          <button type="button" onClick={openCreateDrawer} className="btn btn-primary code-approvals-toolbar-btn">
            <Plus size={15} /> 新增审核人
          </button>
        </div>
      </div>

      {reviewers.length === 0 ? (
        <div className="code-approvals-empty">
          <UserCheck size={34} className="code-approvals-empty-icon" />
          <p className="code-approvals-empty-text">暂无独立审核人员配置，请点击右上角「新增审核人」进行配置</p>
        </div>
      ) : (
        <div className="code-approvals-table-wrap">
          <table className="table code-approvals-table">
            <thead>
              <tr>
                <th>审核人员</th>
                <th>审批类型</th>
                <th>审核作用域</th>
                <th>状态</th>
                <th>备注说明</th>
                <th>配置时间</th>
                <th className="code-approvals-th--right">操作</th>
              </tr>
            </thead>
            <tbody>
              {reviewers.map(item => (
                <tr key={item.id}>
                  <td>
                    <div className="code-approvals-reviewer-cell">
                      <span className="code-approvals-avatar" aria-hidden="true">
                        {getUserInitial(item.user?.name, item.user?.username)}
                      </span>
                      <div className="code-approvals-reviewer-meta">
                        <div className="code-approvals-reviewer-name">
                          {item.user?.name || item.user?.username || `User #${item.user_id}`}
                        </div>
                        <div className="code-approvals-subtext">
                          {item.user?.employee_id || item.user?.username || `ID: #${item.user_id}`}
                          {item.user?.email ? ` · ${item.user.email}` : ''}
                        </div>
                      </div>
                    </div>
                  </td>
                  <td>
                    <span className="badge badge-info code-approvals-badge--inline">
                      {APPROVAL_TYPE_LABELS[item.approval_type] || item.approval_type}
                    </span>
                  </td>
                  <td>
                    <div className="code-approvals-scope-cell">
                      <span className="code-approvals-pill code-approvals-pill--branch">
                        {SCOPE_TYPE_LABELS[item.scope_type] || item.scope_type}
                      </span>
                      <span className="code-approvals-scope-name">{item.scope_name || '-'}</span>
                    </div>
                  </td>
                  <td>
                    <span className={`badge ${item.is_active ? 'badge-success' : 'badge-danger'} code-approvals-badge--inline`}>
                      {item.is_active ? <UserCheck size={13} /> : <UserX size={13} />}
                      {item.is_active ? '已启用' : '已停用'}
                    </span>
                  </td>
                  <td>{item.remark || '-'}</td>
                  <td className="code-approvals-time-cell">
                    {new Date(item.created_at).toLocaleString('zh-CN', { hour12: false })}
                  </td>
                  <td className="code-approvals-td--right">
                    <div className="code-approvals-row-actions">
                      <button
                        type="button"
                        onClick={() => handleToggleActive(item)}
                        className="btn btn-secondary btn-small"
                      >
                        {item.is_active ? '停用' : '启用'}
                      </button>
                      <button
                        type="button"
                        onClick={() => openEditDrawer(item)}
                        className="btn btn-secondary btn-small"
                      >
                        <Edit3 size={13} /> 编辑
                      </button>
                      <button
                        type="button"
                        onClick={() => handleDelete(item)}
                        className="btn btn-danger btn-small"
                      >
                        <Trash2 size={13} /> 删除
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <Drawer
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        width="min(560px, 92vw)"
        className="code-approvals-reviewer-drawer"
        title={editingItem ? '编辑审核人员配置' : '新增审核人员'}
        subtitle="配置独立于管理员角色的审核权限与生效作用域"
        footer={
          <div className="code-approvals-drawer-footer">
            <button
              type="button"
              onClick={() => setDrawerOpen(false)}
              className="btn btn-secondary code-approvals-drawer-btn"
              disabled={submitting}
            >
              取消
            </button>
            <button
              type="submit"
              form="reviewer-config-form"
              className="btn btn-primary code-approvals-drawer-btn"
              disabled={submitting}
            >
              {submitting ? '保存中...' : '确认保存'}
            </button>
          </div>
        }
      >
        {drawerOpen && (
          <form id="reviewer-config-form" onSubmit={handleSubmit} className="code-approvals-reviewer-form">
            {/* 区块 1：审核人员账号 */}
            <section className="code-approvals-form-section">
              <div className="code-approvals-section-header">
                <UserCheck size={16} className="code-approvals-section-icon" />
                <span>审核人员账号</span>
              </div>

              {!editingItem ? (
                <div className="code-approvals-field-group">
                  <label className="code-approvals-field-label">
                    选择账号 <span className="code-approvals-required">*</span>
                  </label>
                  <MemberSearchSelect
                    value={formUserID}
                    onChange={uid => setFormUserID(uid)}
                    fetchFn={authFetch}
                    searchEndpoint={resolveApiUrl('/users', apiBase)}
                    meEndpoint={resolveApiUrl('/me', apiBase)}
                    className="code-approvals-member-select"
                  />
                  <div className="code-approvals-field-hint">
                    支持按姓名或工号输入过滤；所有账号均禁止审批本人发起的单据。
                  </div>
                </div>
              ) : (
                <div className="code-approvals-reviewer-identity">
                  <span className="code-approvals-avatar code-approvals-avatar--lg" aria-hidden="true">
                    {getUserInitial(editingItem.user?.name, editingItem.user?.username)}
                  </span>
                  <div className="code-approvals-reviewer-identity-info">
                    <div className="code-approvals-reviewer-identity-name">
                      {editingItem.user?.name || editingItem.user?.username || `User #${editingItem.user_id}`}
                    </div>
                    <div className="code-approvals-subtext">
                      {editingItem.user?.employee_id || editingItem.user?.username || `ID: #${editingItem.user_id}`}
                      {editingItem.user?.email ? ` · ${editingItem.user.email}` : ''}
                    </div>
                  </div>
                  <span className="code-approvals-pill code-approvals-pill--muted">账号不可变更</span>
                </div>
              )}
            </section>

            {/* 区块 2：审批权限与作用域 */}
            <section className="code-approvals-form-section">
              <div className="code-approvals-section-header">
                <ShieldCheck size={16} className="code-approvals-section-icon" />
                <span>审批权限与作用域</span>
              </div>

              <div className="code-approvals-field-group">
                <label className="code-approvals-field-label">
                  可审批单据类型 <span className="code-approvals-required">*</span>
                </label>
                <div className="code-approvals-option-grid code-approvals-option-grid--3">
                  {APPROVAL_TYPE_OPTIONS.map(opt => {
                    const active = formApprovalType === opt.value
                    return (
                      <label
                        key={opt.value}
                        className={`code-approvals-option-card ${active ? 'code-approvals-option-card--active' : ''}`}
                      >
                        <input
                          type="radio"
                          name="approvalType"
                          value={opt.value}
                          checked={active}
                          onChange={() => setFormApprovalType(opt.value)}
                          className="code-approvals-option-input"
                        />
                        <span className="code-approvals-option-title">{opt.title}</span>
                        <span className="code-approvals-option-desc">{opt.desc}</span>
                      </label>
                    )
                  })}
                </div>
              </div>

              <div className="code-approvals-field-group">
                <label className="code-approvals-field-label">
                  审核作用域粒度 <span className="code-approvals-required">*</span>
                </label>
                <div className="code-approvals-option-grid code-approvals-option-grid--2">
                  {SCOPE_TYPE_OPTIONS.map(opt => {
                    const active = formScopeType === opt.value
                    return (
                      <label
                        key={opt.value}
                        className={`code-approvals-option-card ${active ? 'code-approvals-option-card--active' : ''}`}
                      >
                        <input
                          type="radio"
                          name="scopeType"
                          value={opt.value}
                          checked={active}
                          onChange={() => {
                            setFormScopeType(opt.value)
                            setFormScopeID('')
                          }}
                          className="code-approvals-option-input"
                        />
                        <span className="code-approvals-option-title">{opt.title}</span>
                        <span className="code-approvals-option-desc">{opt.desc}</span>
                      </label>
                    )
                  })}
                </div>
              </div>

              {formScopeType === 'product' && (
                <div className="code-approvals-field-group code-approvals-scope-picker">
                  <label className="code-approvals-field-label">
                    选择所属产品 / 系统 <span className="code-approvals-required">*</span>
                  </label>
                  <select
                    required
                    className="code-select code-approvals-control"
                    value={formScopeID}
                    onChange={e => setFormScopeID(e.target.value ? Number(e.target.value) : '')}
                  >
                    <option value="">请选择产品...</option>
                    {products.map(p => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                </div>
              )}

              {formScopeType === 'subsystem' && (
                <div className="code-approvals-field-group code-approvals-scope-picker">
                  <label className="code-approvals-field-label">
                    选择所属子系统 <span className="code-approvals-required">*</span>
                  </label>
                  <select
                    required
                    className="code-select code-approvals-control"
                    value={formScopeID}
                    onChange={e => setFormScopeID(e.target.value ? Number(e.target.value) : '')}
                  >
                    <option value="">请选择子系统...</option>
                    {subsystems.map(s => (
                      <option key={s.id} value={s.id}>
                        {s.product_name ? `[${s.product_name}] ${s.name}` : s.name}
                      </option>
                    ))}
                  </select>
                </div>
              )}

              {formScopeType === 'managed_group' && (
                <div className="code-approvals-field-group code-approvals-scope-picker">
                  <label className="code-approvals-field-label">
                    选择被管代码组 <span className="code-approvals-required">*</span>
                  </label>
                  <select
                    required
                    className="code-select code-approvals-control"
                    value={formScopeID}
                    onChange={e => setFormScopeID(e.target.value ? Number(e.target.value) : '')}
                  >
                    <option value="">请选择代码组...</option>
                    {groups.map(g => (
                      <option key={g.id} value={g.id}>
                        {g.full_path || g.name}
                      </option>
                    ))}
                  </select>
                </div>
              )}
            </section>

            {/* 区块 3：备注与启用状态 */}
            <section className="code-approvals-form-section">
              <div className="code-approvals-section-header">
                <FileText size={16} className="code-approvals-section-icon" />
                <span>备注与启用状态</span>
              </div>

              <div className="code-approvals-field-group">
                <label className="code-approvals-field-label">备注说明</label>
                <input
                  type="text"
                  className="code-input code-approvals-control"
                  placeholder="例如：架构评审委员会 / XX子系统架构师"
                  value={formRemark}
                  onChange={e => setFormRemark(e.target.value)}
                />
              </div>

              <label className="code-approvals-switch-card">
                <div className="code-approvals-switch-text">
                  <span className="code-approvals-switch-title">立即启用该审核规则</span>
                  <span className="code-approvals-switch-desc">
                    启用后立即具备对应作用域的审批权与待办提醒
                  </span>
                </div>
                <span className="code-approvals-switch">
                  <input
                    type="checkbox"
                    className="code-approvals-switch-input"
                    checked={formIsActive}
                    onChange={e => setFormIsActive(e.target.checked)}
                  />
                  <span className="code-approvals-switch-track" aria-hidden="true" />
                </span>
              </label>
            </section>
          </form>
        )}
      </Drawer>
    </div>
  )
}
