import React, { useState, useEffect } from 'react'
import {
  Shield, RefreshCw, Save, Info, RotateCcw
} from 'lucide-react'
import { ComplianceBaseline, ComplianceRule } from '../types'
import { useToast } from '@code/common'
import {
  getComplianceBaseline,
  getComplianceDefaultRules,
  getErrorMessage,
  triggerComplianceAudit,
  updateComplianceBaseline,
} from '../api'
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

  const [baseline, setBaseline] = useState<ComplianceBaseline | null>(null)
  const [rules, setRules] = useState<ComplianceRule[]>([])
  const [description, setDescription] = useState('')
  const [loading, setLoading] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [auditing, setAuditing] = useState(false)
  const [isDirty, setIsDirty] = useState(false)

  const ensureMergeGateRule = (ruleList: ComplianceRule[]): ComplianceRule[] => {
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
  }

  const fetchBaseline = async () => {
    setLoading(true)
    try {
      const data = await getComplianceBaseline({ apiBase, token })
      setBaseline(data)
      setRules(ensureMergeGateRule(data.rules || []))
      setDescription(data.description || '')
      setIsDirty(false)
    } catch (err) {
      console.error('获取全局合规基线失败:', err)
      showToast('获取全局合规基线失败', 'error')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    fetchBaseline()
  }, [])

  const handleSave = async () => {
    setSubmitting(true)
    try {
      await updateComplianceBaseline(
        {
          name: baseline?.name || '全局合规基线',
          description,
          rules,
        },
        { apiBase, token },
      )
      showToast('全局合规基线配置已保存', 'success')
      setIsDirty(false)
      fetchBaseline()
    } catch (err) {
      showToast(getErrorMessage(err, '保存失败'), 'error')
    } finally {
      setSubmitting(false)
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
            全域代码仓统一适用的研发安全、MR 审核防线、质量门禁与分支合规基准规范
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
                disabled={submitting || !isDirty}
                className={`btn btn-primary btn-small${(!isDirty && !submitting) ? ' code-compliance-save-btn--clean' : ''}`}
              >
                <Save size={14} />
                {submitting ? '保存中...' : (isDirty ? '保存全局配置 *' : '已保存')}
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
                placeholder="说明本全局合规基线的制定原则与管控要求..."
                className="code-compliance-desc-input"
              />
              {baseline?.updated_at && (
                <span className="code-compliance-desc-updated">
                  最近更新: {new Date(baseline.updated_at).toLocaleString('zh-CN')}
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
    </div>
  )
}
