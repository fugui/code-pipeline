import React, { useState, useEffect, useCallback } from 'react'
import {
  Shield, RefreshCw, Save, Info, RotateCcw, Plus, Layers, Trash2, Edit3
} from 'lucide-react'
import { ComplianceBaseline, ComplianceRule, ManagedGroup } from '../types'
import { Modal, useConfirm, useToast } from '@code/common'
import {
  createComplianceBaseline,
  deleteComplianceBaseline,
  getComplianceDefaultRules,
  getErrorMessage,
  listComplianceBaselines,
  listManagedGroups,
  triggerComplianceAudit,
  updateComplianceBaseline,
} from '../api'
import { parseBaselineGroupIds } from '../utils/complianceHelpers'
import './ManagedCompliance.css'

interface ManagedComplianceProps {
  isAdmin?: boolean
  apiBase: string
  token: string
}

const severityLabel: Record<string, { text: string; modifier: string }> = {
  critical: { text: '严重', modifier: 'critical' },
  important: { text: '重要', modifier: 'important' },
  suggestion: { text: '建议', modifier: 'suggestion' },
}

const dimensionLabel: Record<string, string> = {
  global_config: '🌐 全局配置与安全边界',
  mr_review_security: '🛡️ MR 评审防线与防绕过',
  quality_gate: '🚦 质量红线与 CI 门禁',
  traceability: '📋 过程追溯与单据闭环',
  branch_protection: '🔒 分支保护配置',
  branch_hygiene: '🌿 分支卫生健康',
  ownership: '👤 架构归属治理',
  engineering: '🔗 自动化工程接入',
}

const dimensionOrder = [
  'global_config',
  'mr_review_security',
  'quality_gate',
  'traceability',
  'branch_protection',
  'branch_hygiene',
  'ownership',
  'engineering',
]

const ruleDescriptions: Record<string, string> = {
  // global_config
  private_repo_required: '强制所有被管代码仓设为私有访问控制，严禁公开暴露，确保代码资产安全。',
  non_open_source_required: '强制限制代码仓为企业内部资产，禁止对外开源与全网公开访问。',
  request_access_disabled: '禁用非成员主动申请加入代码仓权限的通道，避免权限无序扩散。',
  has_description: '仓库包含明确的作用、架构职责与维护说明信息。',
  has_language: '仓库具备明确的主要编程语言类型标识。',
  repo_storage_limit: '监控仓库总容量（含 Git 历史与 LFS 大文件），防止无节制膨胀。',

  // mr_review_security
  disable_merge_by_self: '【核心红线】严禁创建者自己合并自己的 MR，必须经他人独立双人审核把关。',
  can_force_merge_disabled: '【核心红线】严禁开启特权强制合并，杜绝任何人跳过合规门禁合入代码。',
  reset_approvals_on_push: '【核心防线】当 MR 发生新代码 Push 时强制重置已批准状态，防止审核后偷塞恶意代码。',
  discussions_resolved_required: 'MR 合入前必须解决并关闭所有评审讨论意见（Resolved）。',
  approval_min_approvers: 'MR 合入前必须获得满足法定人数门槛的 Committer 赞成票。',

  // quality_gate
  pipeline_succeed_required: 'MR 合入前关联的持续集成构建流水线必须绿灯成功。',
  must_pass_quality_gate: 'MR 必须满足质量红线门禁指标（覆盖率/圈复杂度/漏洞数等）。',
  mr_codecheck_enabled: 'MR 提交与合并时必须触发静态代码安全与规范扫描（CodeCheck）。',
  forced_rebuild_required: 'MR 最终合并前强制重新触发构建，防止因目标分支更新产生的基线暗病。',

  // traceability
  must_relate_issue: '【研发合规】MR 必须关联需求或缺陷工作项 Issue，杜绝无单变更。',
  issues_check_passed_required: '关联的需求/缺陷单据状态必须有效且已通过工作项状态核验。',
  auto_delete_source_branch: 'MR 合并后自动清理源特性分支，从源头杜绝僵尸分支滋生。',

  // branch_protection
  default_branch_protected: '默认主分支已配置为受保护分支，受控写权限。',
  force_push_disabled: '严禁向受保护主分支执行 git push --force 强推篡改历史。',
  mr_audit_required: '向主分支合入代码必须走 MR 评审流程，禁止直接推送到受保护分支。',

  // branch_hygiene
  stale_unmerged_limit: '仓库内超期未活跃且未合并的僵尸特性分支总数不超过设定上限。',
  stale_merged_limit: '已合入主干但未删除的历史残留分支数不超过设定上限。',

  // ownership & engineering
  has_owner: '代码仓具备明确的第一责任人（Owner）。',
  has_department: '代码仓已明确关联归属组织部门。',
  has_subsystem: '代码仓已明确绑定产品下的业务子系统。',
  committer_group_required: '【权限治理】所有 Committer 必须来源于受控群组（Domain Group），严禁直接挂载散装个人账号。',
  webhook_registered: '代码仓已注册自动化 Webhook，实现事件与 CI/CD 深度联动。',
  merge_gate_registered: '代码仓已注册自动化 Merge Gate 门禁，实现合流前置卡点与深度安全把关。',
}

export const ManagedCompliance: React.FC<ManagedComplianceProps> = ({ isAdmin = true, apiBase, token }) => {
  const { showToast } = useToast()
  const confirmDialog = useConfirm()

  const [baselines, setBaselines] = useState<ComplianceBaseline[]>([])
  const [activeBaselineId, setActiveBaselineId] = useState<number | null>(null)
  const [groups, setGroups] = useState<ManagedGroup[]>([])
  const [rules, setRules] = useState<ComplianceRule[]>([])
  const [description, setDescription] = useState('')
  const [loading, setLoading] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [auditing, setAuditing] = useState(false)
  const [isDirty, setIsDirty] = useState(false)

  // 多基线新建/编辑弹窗状态
  const [modalOpen, setModalOpen] = useState(false)
  const [modalMode, setModalMode] = useState<'create' | 'edit'>('create')
  const [draftName, setDraftName] = useState('')
  const [draftDescription, setDraftDescription] = useState('')
  const [draftIsDefault, setDraftIsDefault] = useState(false)
  const [draftGroupIds, setDraftGroupIds] = useState<number[]>([])
  const [modalSaving, setModalSaving] = useState(false)

  const ensureMergeGateRule = useCallback((ruleList: ComplianceRule[]): ComplianceRule[] => {
    if (!ruleList.some(r => r.check_key === 'merge_gate_registered')) {
      return [
        ...ruleList,
        {
          dimension: 'engineering',
          check_key: 'merge_gate_registered',
          label: 'Merge Gate 已注册',
          severity: 'important',
          enabled: true,
          threshold: 0,
        },
      ]
    }
    return ruleList
  }, [])

  const applySelectedBaseline = useCallback((item: ComplianceBaseline | null) => {
    if (!item) {
      setActiveBaselineId(null)
      setRules([])
      setDescription('')
      setIsDirty(false)
      return
    }
    setActiveBaselineId(item.id)
    setRules(ensureMergeGateRule(item.rules || []))
    setDescription(item.description || '')
    setIsDirty(false)
  }, [ensureMergeGateRule])

  const fetchData = useCallback(async (preferredId?: number) => {
    setLoading(true)
    try {
      const [baselineList, groupList] = await Promise.all([
        listComplianceBaselines({ apiBase, token }),
        listManagedGroups({ apiBase, token }).catch(() => [] as ManagedGroup[]),
      ])
      const list = Array.isArray(baselineList) ? baselineList : []
      setBaselines(list)
      setGroups(Array.isArray(groupList) ? groupList : [])

      const targetId = preferredId ?? activeBaselineId
      const selected =
        (targetId ? list.find(b => b.id === targetId) : undefined) ||
        list.find(b => b.is_default) ||
        list[0] ||
        null
      applySelectedBaseline(selected)
    } catch (err) {
      console.error('获取合规基线列表失败:', err)
      showToast('获取合规基线列表失败', 'error')
    } finally {
      setLoading(false)
    }
  }, [activeBaselineId, apiBase, applySelectedBaseline, showToast, token])

  useEffect(() => {
    fetchData()
  }, [])

  const activeBaseline = baselines.find(b => b.id === activeBaselineId) || baselines[0] || null

  const handleSave = async () => {
    if (!activeBaseline) return
    setSubmitting(true)
    try {
      await updateComplianceBaseline(
        activeBaseline.id,
        {
          name: activeBaseline.name,
          description,
          rules,
          is_default: activeBaseline.is_default,
          group_ids: parseBaselineGroupIds(activeBaseline.group_ids),
        },
        { apiBase, token },
      )
      showToast(`基线「${activeBaseline.name}」配置已保存`, 'success')
      setIsDirty(false)
      fetchData(activeBaseline.id)
    } catch (err) {
      showToast(getErrorMessage(err, '保存失败'), 'error')
    } finally {
      setSubmitting(false)
    }
  }

  const openCreateModal = () => {
    setModalMode('create')
    setDraftName('')
    setDraftDescription('')
    setDraftIsDefault(false)
    setDraftGroupIds([])
    setModalOpen(true)
  }

  const openEditModal = () => {
    if (!activeBaseline) return
    setModalMode('edit')
    setDraftName(activeBaseline.name)
    setDraftDescription(activeBaseline.description || '')
    setDraftIsDefault(activeBaseline.is_default)
    setDraftGroupIds(parseBaselineGroupIds(activeBaseline.group_ids))
    setModalOpen(true)
  }

  const toggleDraftGroupId = (groupId: number) => {
    setDraftGroupIds(prev => (
      prev.includes(groupId) ? prev.filter(id => id !== groupId) : [...prev, groupId]
    ))
  }

  const handleSaveBaselineMeta = async (e: React.FormEvent) => {
    e.preventDefault()
    const trimmedName = draftName.trim()
    if (!trimmedName) {
      showToast('请输入合规基线名称', 'error')
      return
    }
    setModalSaving(true)
    try {
      if (modalMode === 'create') {
        const defaultRules = await getComplianceDefaultRules({ apiBase, token })
        const created = await createComplianceBaseline(
          {
            name: trimmedName,
            description: draftDescription.trim(),
            is_default: draftIsDefault,
            group_ids: draftGroupIds,
            rules: ensureMergeGateRule(defaultRules || []),
          },
          { apiBase, token },
        )
        showToast(`已创建合规基线「${created.name}」`, 'success')
        setModalOpen(false)
        await fetchData(created.id)
      } else if (activeBaseline) {
        const updated = await updateComplianceBaseline(
          activeBaseline.id,
          {
            name: trimmedName,
            description: draftDescription.trim(),
            is_default: draftIsDefault,
            group_ids: draftGroupIds,
            rules,
          },
          { apiBase, token },
        )
        showToast(`已更新合规基线「${updated.name}」`, 'success')
        setModalOpen(false)
        await fetchData(updated.id)
      }
    } catch (err) {
      showToast(getErrorMessage(err, '保存基线模板失败'), 'error')
    } finally {
      setModalSaving(false)
    }
  }

  const handleDeleteBaseline = async () => {
    if (!activeBaseline || activeBaseline.is_default) return
    const ok = await confirmDialog({
      title: `确认删除基线「${activeBaseline.name}」？`,
      content: '删除后，原先绑定此基线的代码组将自动回退继承上级父组基线或全局默认基线。',
      type: 'danger',
      confirmText: '确认删除',
    })
    if (!ok) return
    try {
      await deleteComplianceBaseline(activeBaseline.id, { apiBase, token })
      showToast(`已删除合规基线「${activeBaseline.name}」`, 'success')
      await fetchData()
    } catch (err) {
      showToast(getErrorMessage(err, '删除基线失败'), 'error')
    }
  }

  const resetToDefault = async () => {
    try {
      const defaultRules = await getComplianceDefaultRules({ apiBase, token })
      setRules(ensureMergeGateRule(defaultRules || []))
      setIsDirty(true)
      showToast('已重置为系统内置默认规则（点击保存后生效）', 'info')
    } catch {
      showToast('重置失败', 'error')
    }
  }

  const triggerAudit = async () => {
    setAuditing(true)
    try {
      const data = await triggerComplianceAudit({ apiBase, token })
      showToast(
        data.already_running
          ? `已有全量合规巡检任务 #${data.job_id} 正在执行`
          : `已提交全量合规巡检任务 #${data.job_id}`,
        'success',
      )
    } catch (err) {
      showToast(getErrorMessage(err, '巡检失败'), 'error')
    } finally {
      setAuditing(false)
    }
  }

  const toggleRule = (checkKey: string) => {
    setRules(prev => prev.map(r => r.check_key === checkKey ? { ...r, enabled: !r.enabled } : r))
    setIsDirty(true)
  }

  const updateThreshold = (checkKey: string, val: number) => {
    setRules(prev => prev.map(r => r.check_key === checkKey ? { ...r, threshold: val } : r))
    setIsDirty(true)
  }

  // 按维度分组
  const groupRulesByDimension = (ruleList: ComplianceRule[]) => {
    const map: Record<string, ComplianceRule[]> = {}
    for (const r of ruleList) {
      if (!map[r.dimension]) map[r.dimension] = []
      map[r.dimension].push(r)
    }
    return map
  }

  const enabledCount = rules.filter(r => r.enabled).length
  const criticalCount = rules.filter(r => r.enabled && r.severity === 'critical').length
  const importantCount = rules.filter(r => r.enabled && r.severity === 'important').length
  const suggestionCount = rules.filter(r => r.enabled && r.severity === 'suggestion').length

  const getThresholdUnit = (checkKey: string) => {
    if (checkKey === 'repo_storage_limit') return 'MB'
    if (checkKey === 'approval_min_approvers') return '位'
    return '个'
  }

  const getThresholdPrefix = (checkKey: string) => {
    if (checkKey === 'approval_min_approvers') return '门限:'
    return '上限:'
  }

  return (
    <div className="animate-fade-in code-page code-compliance-page">
      {/* 页头 */}
      <div className="code-page-header code-compliance-header">
        <div>
          <h2 className="code-compliance-title">
            <Shield size={24} className="code-compliance-title-icon" />
            代码仓合规基线配置
          </h2>
          <p className="code-compliance-subtitle">
            支持全局默认基线与按代码组层级绑定的多套合规模板（特定子组优先于父组与全局默认）
          </p>
        </div>
        <div className="code-compliance-actions">
          <button onClick={triggerAudit} disabled={auditing} className="btn btn-secondary btn-small">
            <RefreshCw size={14} className={auditing ? 'animate-spin' : ''} />
            {auditing ? '巡检中...' : '全量合规巡检'}
          </button>
          {isAdmin && (
            <>
              <button onClick={resetToDefault} className="btn btn-secondary btn-small" title="重置为系统默认配置">
                <RotateCcw size={14} />
                恢复默认
              </button>
              <button
                onClick={handleSave}
                disabled={submitting || !isDirty || !activeBaseline}
                className={`btn btn-primary btn-small${(!isDirty && !submitting) ? ' code-compliance-save-btn--clean' : ''}`}
              >
                <Save size={14} />
                {submitting ? '保存中...' : (isDirty ? '保存当前基线 *' : '已保存')}
              </button>
            </>
          )}
        </div>
      </div>

      {loading ? (
        <div className="code-page-state">
          <RefreshCw size={20} className="animate-spin code-compliance-loading-icon" />
          <div>加载合规基线中...</div>
        </div>
      ) : (
        <>
          {/* 多基线切换与绑定代码组工具栏 */}
          <div className="glass-card code-compliance-switcher">
            <div className="code-compliance-switcher-row">
              <div className="code-compliance-tabs" role="tablist" aria-label="合规基线模板切换">
                {baselines.map(item => {
                  const isActive = activeBaseline?.id === item.id
                  const boundIds = parseBaselineGroupIds(item.group_ids)
                  return (
                    <button
                      key={item.id}
                      type="button"
                      role="tab"
                      aria-selected={isActive}
                      onClick={() => applySelectedBaseline(item)}
                      className={`code-compliance-tab${isActive ? ' code-compliance-tab--active' : ''}`}
                    >
                      <span>{item.name}</span>
                      {item.is_default && (
                        <span className="code-compliance-tab-badge code-compliance-tab-badge--default">默认</span>
                      )}
                      {boundIds.length > 0 && (
                        <span className="code-compliance-tab-badge">{boundIds.length} 组</span>
                      )}
                    </button>
                  )
                })}
              </div>
              {isAdmin && (
                <div className="code-compliance-switcher-actions">
                  <button type="button" onClick={openCreateModal} className="btn btn-primary btn-small">
                    <Plus size={14} />
                    新建基线
                  </button>
                  {activeBaseline && (
                    <button type="button" onClick={openEditModal} className="btn btn-secondary btn-small">
                      <Edit3 size={14} />
                      编辑模板与绑定组
                    </button>
                  )}
                  {activeBaseline && !activeBaseline.is_default && baselines.length > 1 && (
                    <button type="button" onClick={handleDeleteBaseline} className="btn btn-danger btn-small">
                      <Trash2 size={14} />
                      删除基线
                    </button>
                  )}
                </div>
              )}
            </div>
            {activeBaseline && (
              <div className="code-compliance-scope-bar">
                <Layers size={14} className="code-compliance-desc-icon" />
                <span className="code-compliance-scope-label">适用范围：</span>
                {(() => {
                  const boundIds = parseBaselineGroupIds(activeBaseline.group_ids)
                  if (boundIds.length === 0) {
                    return (
                      <span className="code-compliance-scope-hint">
                        {activeBaseline.is_default
                          ? '全局兜底基线（所有未匹配专属代码组模板的仓库均继承此基线）'
                          : '暂未绑定代码组，请在「编辑模板与绑定组」中选择适用的代码组'}
                      </span>
                    )
                  }
                  const groupById = new Map<number, ManagedGroup>()
                  groups.forEach(g => groupById.set(g.id, g))
                  return (
                    <div className="code-compliance-scope-pills">
                      {boundIds.map(gid => {
                        const grp = groupById.get(gid)
                        return (
                          <span key={gid} className="code-compliance-scope-pill">
                            {grp ? (grp.full_path || grp.name) : `代码组 #${gid}`}
                          </span>
                        )
                      })}
                    </div>
                  )
                })()}
              </div>
            )}
          </div>

          {/* 概览统计行 */}
          <div className="code-compliance-kpi-grid">
            {[
              { label: '生效规则数', value: enabledCount, sub: `共 ${rules.length} 项`, tone: 'primary' },
              { label: '严重 (Critical)', value: criticalCount, sub: '项已启用', tone: 'critical' },
              { label: '重要 (Important)', value: importantCount, sub: '项已启用', tone: 'important' },
              { label: '建议 (Suggestion)', value: suggestionCount, sub: '项已启用', tone: 'suggestion' },
            ].map(kpi => (
              <div key={kpi.label} className="glass-card code-compliance-kpi-card">
                <div className="code-compliance-kpi-label">{kpi.label}</div>
                <div className={`code-compliance-kpi-value code-compliance-kpi-value--${kpi.tone}`}>{kpi.value}</div>
                <div className="code-compliance-kpi-sub">{kpi.sub}</div>
              </div>
            ))}
          </div>

          {/* 基线描述 + 更新时间 */}
          {isAdmin && (
            <div className="glass-card code-compliance-desc-bar">
              <label className="code-compliance-desc-label">
                <Info size={14} className="code-compliance-desc-icon" />
                基线描述说明
              </label>
              <input
                value={description}
                onChange={e => { setDescription(e.target.value); setIsDirty(true) }}
                placeholder="说明本合规基线模板的制定原则与适用团队要求..."
                className="code-compliance-desc-input"
              />
              {activeBaseline?.updated_at && (
                <span className="code-compliance-desc-updated">
                  最近更新: {new Date(activeBaseline.updated_at).toLocaleString('zh-CN')}
                </span>
              )}
            </div>
          )}

          {/* 维度规则配置区域 */}
          {(() => {
            const sorted = Object.entries(groupRulesByDimension(rules))
              .sort(([a], [b]) => {
                const ia = dimensionOrder.indexOf(a)
                const ib = dimensionOrder.indexOf(b)
                return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib)
              })

            const renderRule = (rule: ComplianceRule) => {
              const sev = severityLabel[rule.severity]
              const severityModifier = rule.enabled && sev
                ? `code-compliance-rule-severity--${sev.modifier}`
                : 'code-compliance-rule-severity--disabled'
              return (
                <div
                  key={rule.check_key}
                  className={`code-compliance-rule-item${rule.enabled ? '' : ' code-compliance-rule-item--disabled'}`}
                >
                  <div className="code-compliance-rule-main">
                    <input
                      type="checkbox"
                      disabled={!isAdmin}
                      checked={rule.enabled}
                      onChange={() => toggleRule(rule.check_key)}
                      className={`code-compliance-rule-checkbox${isAdmin ? ' code-compliance-rule-checkbox--interactive' : ''}`}
                    />
                    <span className={`code-compliance-rule-severity ${severityModifier}`}>
                      {sev?.text}
                    </span>
                    <div className="code-compliance-rule-info">
                      <div className={`code-compliance-rule-label${rule.enabled ? '' : ' code-compliance-rule-label--disabled'}`}>
                        {rule.label}
                      </div>
                      {ruleDescriptions[rule.check_key] && (
                        <div className="code-compliance-rule-desc">
                          {ruleDescriptions[rule.check_key]}
                        </div>
                      )}
                    </div>
                  </div>
                  {rule.threshold > 0 && (
                    <div className="code-compliance-rule-threshold">
                      <span className="code-compliance-threshold-prefix">{getThresholdPrefix(rule.check_key)}</span>
                      <input
                        type="number"
                        disabled={!isAdmin || !rule.enabled}
                        value={rule.threshold}
                        onChange={e => updateThreshold(rule.check_key, parseInt(e.target.value) || 0)}
                        className="code-compliance-threshold-input"
                      />
                      <span className="code-compliance-threshold-unit">{getThresholdUnit(rule.check_key)}</span>
                    </div>
                  )}
                </div>
              )
            }

            return (
              <div className="code-compliance-dim-grid">
                {sorted.map(([dim, dimRules]) => (
                  <div key={dim} className="glass-card code-compliance-dim-card">
                    <h3 className="code-compliance-dim-title">
                      {dimensionLabel[dim] || dim}
                    </h3>
                    <div className="code-compliance-rule-list">
                      {dimRules.map(renderRule)}
                    </div>
                  </div>
                ))}
              </div>
            )
          })()}
        </>
      )}

      {/* 新建 / 编辑多基线模板弹窗 */}
      <Modal
        open={modalOpen}
        onClose={() => {
          if (!modalSaving) setModalOpen(false)
        }}
        title={modalMode === 'create' ? '新建合规基线模板' : '编辑基线模板与绑定代码组'}
        width="md"
        maskClosable={!modalSaving}
      >
        <form onSubmit={handleSaveBaselineMeta} className="code-compliance-modal-form">
          <div className="code-compliance-modal-field">
            <label htmlFor="baseline-name-input" className="code-compliance-modal-label">
              模板名称
            </label>
            <input
              id="baseline-name-input"
              value={draftName}
              onChange={e => setDraftName(e.target.value)}
              placeholder="例如：核心金融产品线基线"
              required
              className="code-compliance-modal-input"
            />
          </div>

          <div className="code-compliance-modal-field">
            <label htmlFor="baseline-desc-input" className="code-compliance-modal-label">
              模板说明
            </label>
            <textarea
              id="baseline-desc-input"
              rows={2}
              value={draftDescription}
              onChange={e => setDraftDescription(e.target.value)}
              placeholder="描述该基线适用的代码组范围与治理重点"
              className="code-compliance-modal-textarea"
            />
          </div>

          <div className="code-compliance-modal-field">
            <label className="code-compliance-modal-checkbox-row">
              <input
                type="checkbox"
                checked={draftIsDefault}
                disabled={modalMode === 'edit' && Boolean(activeBaseline?.is_default)}
                onChange={e => setDraftIsDefault(e.target.checked)}
              />
              <span>设为全局默认兜底基线（仅保留一个默认模板）</span>
            </label>
          </div>

          <div className="code-compliance-modal-field">
            <div className="code-compliance-modal-label">
              绑定被管代码组（已选 {draftGroupIds.length} 个；巡检按子组优先于父组规则匹配）
            </div>
            {groups.length === 0 ? (
              <div className="code-compliance-modal-empty">暂无可绑定的被管代码组</div>
            ) : (
              <div className="code-compliance-group-list">
                {groups.map(grp => {
                  const checked = draftGroupIds.includes(grp.id)
                  return (
                    <label
                      key={grp.id}
                      className={`code-compliance-group-option${checked ? ' code-compliance-group-option--selected' : ''}`}
                    >
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={() => toggleDraftGroupId(grp.id)}
                      />
                      <span className="code-compliance-group-name">{grp.full_path || grp.name}</span>
                    </label>
                  )
                })}
              </div>
            )}
          </div>

          <div className="code-compliance-modal-footer">
            <button
              type="button"
              disabled={modalSaving}
              onClick={() => setModalOpen(false)}
              className="btn btn-secondary btn-small"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={modalSaving}
              className="btn btn-primary btn-small"
            >
              {modalSaving ? '保存中...' : '确认保存'}
            </button>
          </div>
        </form>
      </Modal>
    </div>
  )
}
