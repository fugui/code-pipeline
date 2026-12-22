import React, { useEffect, useMemo, useState } from 'react'
import { Modal } from '@code/common'
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  Edit3,
  GitBranch,
  KeyRound,
  Link2Off,
  Lock,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  XCircle,
} from 'lucide-react'
import type {
  ApplyRemediationRequest,
  CodeHubOAuthStatus,
  RemediationExecutionResponse,
  RemediationPlan,
  RepoComplianceReport,
} from '../../../types'
import {
  getDefaultSelectedRemediationKeys,
  groupRemediationPlanItems,
  hasPermissionDeniedResult,
  hasSelectedBlockingKey,
  isRepoCoveredByOAuthGrant,
  resolveManagedRepoResourcePath,
} from '../../../utils/complianceHelpers'
import type { ManagedDrawerTab } from '../../../utils/managedRepoLinkage'
import type { ManagedRepository } from '../types'
import './ComplianceRemediationModal.css'

export interface ComplianceRemediationModalProps {
  open: boolean
  activeRepo: ManagedRepository | null
  currentReport: RepoComplianceReport | null
  plan: RemediationPlan | null
  executionResult: RemediationExecutionResponse | null
  isLoadingPlan: boolean
  isApplying: boolean
  oauthStatus: CodeHubOAuthStatus | null
  isRevokingIdentity: boolean
  onClose: () => void
  onRefreshPlan: (repoId: number) => void
  onApply: (repoId: number, payload: ApplyRemediationRequest) => void
  onOpenEditDrawer: (repo: ManagedRepository) => void
  onSwitchDrawerTab: (tab: ManagedDrawerTab) => void
  onAuthorizeIdentity: (repoPath?: string) => void
  onRevokeIdentity: () => void
}

const METADATA_GUIDE_KEYS = new Set([
  'has_description',
  'has_language',
  'has_owner',
  'has_department',
  'has_subsystem',
])

const BRANCH_GUIDE_KEYS = new Set([
  'stale_merged_limit',
  'stale_unmerged_limit',
])

export const ComplianceRemediationModal: React.FC<ComplianceRemediationModalProps> = ({
  open,
  activeRepo,
  currentReport,
  plan,
  executionResult,
  isLoadingPlan,
  isApplying,
  oauthStatus,
  isRevokingIdentity,
  onClose,
  onRefreshPlan,
  onApply,
  onOpenEditDrawer,
  onSwitchDrawerTab,
  onAuthorizeIdentity,
  onRevokeIdentity,
}) => {
  const [selectedKeys, setSelectedKeys] = useState<string[]>([])
  const [ackBlocking, setAckBlocking] = useState(false)

  useEffect(() => {
    if (plan) {
      setSelectedKeys(getDefaultSelectedRemediationKeys(plan.items))
      setAckBlocking(false)
    } else {
      setSelectedKeys([])
      setAckBlocking(false)
    }
  }, [plan])

  const grouped = useMemo(() => groupRemediationPlanItems(plan?.items), [plan])
  const selectedSet = useMemo(() => new Set(selectedKeys), [selectedKeys])
  const blockingSelected = useMemo(
    () => hasSelectedBlockingKey(plan?.items, selectedKeys),
    [plan, selectedKeys],
  )

  const toggleKey = (checkKey: string, disabled: boolean) => {
    if (disabled || isApplying) return
    setSelectedKeys((prev) =>
      prev.includes(checkKey) ? prev.filter((k) => k !== checkKey) : [...prev, checkKey],
    )
  }

  const execLog = executionResult?.remediation_log || executionResult?.log
  const execResults = execLog?.item_results || []
  const hasPermErr = hasPermissionDeniedResult(execResults)
  const hintAccount =
    executionResult?.service_account_hint || plan?.service_account_hint || '平台服务账号'

  // CodeHub 用户身份授权横幅：未授权或已失效时提示将回落服务账号并提供授权入口
  const oauthEnabled = oauthStatus?.enabled === true
  const oauthAuthorized = oauthEnabled && oauthStatus?.authorized === true
  const oauthInvalid = oauthEnabled && !oauthAuthorized && oauthStatus?.status === 'invalid'
  const identityExpiry = oauthAuthorized && oauthStatus?.expires_at
    ? new Date(oauthStatus.expires_at).toLocaleDateString('zh-CN')
    : ''
  const grantedResources = oauthAuthorized ? (oauthStatus?.granted_resources ?? []) : []
  const grantedResourcesSummary =
    grantedResources.length > 2
      ? `${grantedResources.slice(0, 2).join('、')} 等 ${grantedResources.length} 个仓库`
      : grantedResources.join('、')
  const currentRepoPath = useMemo(
    () => resolveManagedRepoResourcePath(activeRepo, plan?.repo_path),
    [activeRepo, plan?.repo_path],
  )
  const oauthCoversCurrentRepo =
    oauthAuthorized && isRepoCoveredByOAuthGrant(grantedResources, currentRepoPath)
  const oauthScopeMismatch = oauthAuthorized && !oauthCoversCurrentRepo

  const renderIdentityBanner = () => {
    if (!oauthEnabled || executionResult || isApplying) return null
    if (oauthAuthorized && oauthCoversCurrentRepo) {
      return (
        <div
          className="code-mrepo-rem-banner code-mrepo-rem-banner--success"
          title={grantedResources.length > 0 ? `已授权仓库：${grantedResources.join(', ')}` : undefined}
        >
          <KeyRound size={16} className="code-mrepo-rem-banner-icon" />
          <div>
            本次修复将以<strong>您的 CodeHub 身份</strong>执行，CodeHub 侧操作记录为本人账号
            {identityExpiry && <>（授权有效期至 {identityExpiry}，平台自动续期）</>}
            {grantedResourcesSummary && <>，已授权仓库：{grantedResourcesSummary}</>}。
          </div>
          <button
            type="button"
            className="btn btn-secondary btn-small code-mrepo-rem-banner-action"
            disabled={isRevokingIdentity}
            onClick={onRevokeIdentity}
          >
            <Link2Off size={12} />
            {isRevokingIdentity ? '解除中...' : '解除授权'}
          </button>
        </div>
      )
    }
    if (oauthScopeMismatch) {
      return (
        <div
          className="code-mrepo-rem-banner code-mrepo-rem-banner--warning"
          title={grantedResources.length > 0 ? `当前已授权仓库：${grantedResources.join(', ')}` : undefined}
        >
          <ShieldAlert size={16} className="code-mrepo-rem-banner-icon" />
          <div>
            您当前的 CodeHub 授权仅绑定仓库 <strong>{grantedResourcesSummary}</strong>，未覆盖当前仓库{' '}
            <strong>{currentRepoPath || activeRepo?.name || '当前仓库'}</strong>，本次修复将回落至
            <strong>平台服务账号</strong>（<code>{hintAccount}</code>）执行。如需以本人身份执行，请为当前仓库重新授权。
          </div>
          <div className="code-mrepo-rem-banner-actions">
            <button
              type="button"
              className="btn btn-primary btn-small"
              onClick={() => onAuthorizeIdentity(currentRepoPath)}
            >
              <KeyRound size={12} />
              为当前仓库授权
            </button>
            <button
              type="button"
              className="btn btn-secondary btn-small"
              disabled={isRevokingIdentity}
              onClick={onRevokeIdentity}
            >
              <Link2Off size={12} />
              {isRevokingIdentity ? '解除中...' : '解除授权'}
            </button>
          </div>
        </div>
      )
    }
    if (oauthInvalid) {
      return (
        <div
          className="code-mrepo-rem-banner code-mrepo-rem-banner--danger"
          title={oauthStatus?.last_refresh_error || undefined}
        >
          <ShieldAlert size={16} className="code-mrepo-rem-banner-icon" />
          <div>
            您的 CodeHub 授权已失效，本次修复将回落至<strong>平台服务账号</strong>（
            <code>{hintAccount}</code>）执行，请重新授权本人身份。
          </div>
          <button
            type="button"
            className="btn btn-primary btn-small code-mrepo-rem-banner-action"
            onClick={() => onAuthorizeIdentity(currentRepoPath)}
          >
            <KeyRound size={12} />
            重新授权
          </button>
        </div>
      )
    }
    return (
      <div className="code-mrepo-rem-banner code-mrepo-rem-banner--warning">
        <ShieldAlert size={16} className="code-mrepo-rem-banner-icon" />
        <div>
          您尚未授权 CodeHub 用户身份，本次修复将以<strong>平台服务账号</strong>（
          <code>{hintAccount}</code>）名义执行。授权后操作将以您本人身份落账，便于审计追踪。
        </div>
        <button
          type="button"
          className="btn btn-primary btn-small code-mrepo-rem-banner-action"
          onClick={() => onAuthorizeIdentity(currentRepoPath)}
        >
          <KeyRound size={12} />
          授权本人身份
        </button>
      </div>
    )
  }

  const canSubmit =
    !isLoadingPlan &&
    !isApplying &&
    !!activeRepo &&
    !!plan &&
    selectedKeys.length > 0 &&
    (!blockingSelected || ackBlocking)

  const renderFooter = () => {
    if (executionResult) {
      return (
        <div className="code-mrepo-rem-footer">
          <div className="code-mrepo-rem-footer-meta">
            {execLog ? `流水 #${execLog.id} · 状态：${execLog.status}` : '修复执行已完成'}
          </div>
          <div className="code-mrepo-rem-footer-actions">
            {activeRepo && (
              <button
                type="button"
                onClick={() => onRefreshPlan(activeRepo.id)}
                disabled={isLoadingPlan}
                className="btn btn-secondary"
              >
                <RefreshCw size={14} className={isLoadingPlan ? 'animate-spin' : ''} />
                重新生成预览
              </button>
            )}
            <button type="button" onClick={onClose} className="btn btn-primary">
              完成并关闭
            </button>
          </div>
        </div>
      )
    }

    return (
      <div className="code-mrepo-rem-footer">
        <div className="code-mrepo-rem-footer-meta">
          {plan
            ? `已勾选 ${selectedKeys.length} 项待下发配置${blockingSelected ? '（含阻断类强门禁）' : ''}`
            : '正在加载合规修复计划...'}
        </div>
        <div className="code-mrepo-rem-footer-actions">
          <button
            type="button"
            onClick={onClose}
            disabled={isApplying}
            className="btn btn-secondary"
          >
            取消
          </button>
          {activeRepo && (
            <button
              type="button"
              disabled={!canSubmit}
              onClick={() => {
                if (!activeRepo || !plan) return
                onApply(activeRepo.id, {
                  plan_hash: plan.plan_hash,
                  check_keys: selectedKeys,
                  acknowledge_blocking: blockingSelected ? ackBlocking : false,
                })
              }}
              className="btn btn-primary"
            >
              {isApplying ? (
                <>
                  <RefreshCw size={14} className="animate-spin" />
                  下发修复并复检中...
                </>
              ) : (
                <>
                  <Sparkles size={14} />
                  执行一键合格 ({selectedKeys.length})
                </>
              )}
            </button>
          )}
        </div>
      </div>
    )
  }

  return (
    <Modal
      open={open}
      onClose={() => {
        if (!isApplying) onClose()
      }}
      title={activeRepo ? `一键合格 · ${activeRepo.name}` : '一键合格合规修复'}
      subtitle="Dry-Run Diff 预览、Pre-flight 前置预检与安全防误伤下发"
      width="lg"
      maskClosable={!isApplying}
      keyboard={!isApplying}
      footer={renderFooter()}
    >
      <div className="code-mrepo-rem-body">
        {renderIdentityBanner()}

        {isLoadingPlan && (
          <div className="code-mrepo-rem-loading">
            <RefreshCw size={22} className="animate-spin" />
            <div>正在实时采集远端仓库配置并执行 Pre-flight 预检...</div>
          </div>
        )}

        {!isLoadingPlan && executionResult && (
          <>
            {hasPermErr && (
              <div className="code-mrepo-rem-banner code-mrepo-rem-banner--danger">
                <Lock size={16} className="code-mrepo-rem-banner-icon" />
                <div>
                  <strong>远端仓库写权限不足（403 CH.00401008）：</strong>
                  请平台管理员或仓库负责人将服务账号 <code>{hintAccount}</code>{' '}
                  加入目标代码仓或所在群组的 Maintainer/Owner 写权限后，再重新执行一键合格。
                </div>
              </div>
            )}

            <div className="code-mrepo-rem-result-summary">
              <div className="code-mrepo-rem-result-score">
                <ShieldCheck size={18} />
                <span>
                  {executionResult.report
                    ? `Verify 自动复检结果：${executionResult.report.grade} 级 · ${executionResult.report.score} 分`
                    : '配置下发已完成'}
                </span>
                {currentReport && executionResult.report && (
                  <span className="code-badge code-badge--info">
                    原得分 {currentReport.score} 分
                  </span>
                )}
              </div>
              {execLog && (
                <span
                  className={`code-badge ${
                    execLog.status === 'success'
                      ? 'code-badge--success'
                      : execLog.status === 'partial_failed'
                        ? 'code-badge--warning'
                        : 'code-badge--danger'
                  }`}
                >
                  {execLog.status}
                </span>
              )}
            </div>

            <div className="code-mrepo-rem-section">
              <div className="code-mrepo-rem-section-header">
                <span className="code-mrepo-rem-section-title">逐项执行明细</span>
                <span className="code-mrepo-rem-section-hint">
                  已落盘脱敏修改前快照，支持随时在抽屉底部回滚
                </span>
              </div>
              <div className="code-mrepo-rem-list">
                {execResults.map((item) => (
                  <div key={item.check_key} className="code-mrepo-rem-row">
                    <div className="code-mrepo-rem-item-body">
                      <div className="code-mrepo-rem-item-head">
                        <span
                          className={`code-badge ${
                            item.status === 'success'
                              ? 'code-badge--success'
                              : item.status === 'skipped'
                                ? 'code-badge--muted'
                                : 'code-badge--danger'
                          }`}
                        >
                          {item.status === 'success' ? (
                            <CheckCircle2 size={12} />
                          ) : (
                            <XCircle size={12} />
                          )}{' '}
                          {item.status === 'success'
                            ? '成功'
                            : item.status === 'skipped'
                              ? '跳过'
                              : '失败'}
                        </span>
                        {item.error_code && (
                          <span className="code-badge code-badge--danger">{item.error_code}</span>
                        )}
                        <span className="code-mrepo-rem-item-title">{item.label}</span>
                        <span className="code-mrepo-rem-item-key">{item.check_key}</span>
                      </div>
                      <div className="code-mrepo-rem-diff">
                        <span className="code-mrepo-rem-val code-mrepo-rem-val--before">
                          {item.before_value || '-'}
                        </span>
                        <ArrowRight size={13} className="code-mrepo-rem-arrow" />
                        <span className="code-mrepo-rem-val code-mrepo-rem-val--target">
                          {item.target_value || '-'}
                        </span>
                      </div>
                      {item.error_reason && (
                        <div className="code-mrepo-rem-warning-text">
                          <AlertTriangle size={13} />
                          <span>{item.error_reason}</span>
                        </div>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            </div>
          </>
        )}

        {!isLoadingPlan && !executionResult && plan && plan.items.length === 0 && (
          <div className="code-mrepo-rem-empty">
            <ShieldCheck size={28} />
            <div>当前仓库所有启用合规规则均已达标，无需配置修复！</div>
          </div>
        )}

        {!isLoadingPlan && !executionResult && plan && plan.items.length > 0 && (
          <>
            <div className="code-mrepo-rem-banner code-mrepo-rem-banner--info">
              <ShieldAlert size={16} className="code-mrepo-rem-banner-icon" />
              <div>
                系统已按风险分级为您默认勾选<strong>低风险安全项（safe）</strong>。强门禁阻断类配置需通过
                Pre-flight 预检并显式确认后下发；所有更改在落盘脱敏快照后支持按本次改动字段精确回滚。
              </div>
            </div>

            {grouped.safeAuto.length > 0 && (
              <div className="code-mrepo-rem-section">
                <div className="code-mrepo-rem-section-header">
                  <span className="code-mrepo-rem-section-title">
                    <ShieldCheck size={15} /> 低风险安全配置（默认推荐勾选）
                  </span>
                  <span className="code-mrepo-rem-section-hint">
                    不影响日常合规 MR 提交，共 {grouped.safeAuto.length} 项
                  </span>
                </div>
                <div className="code-mrepo-rem-list">
                  {grouped.safeAuto.map((item) => {
                    const disabled = !item.preflight_passed
                    const checked = selectedSet.has(item.check_key)
                    return (
                      <div
                        key={item.check_key}
                        className={`code-mrepo-rem-row${disabled ? ' code-mrepo-rem-row--disabled' : ''}`}
                      >
                        <label className="code-mrepo-rem-check-label">
                          <input
                            type="checkbox"
                            className="code-mrepo-rem-checkbox"
                            checked={checked}
                            disabled={disabled || isApplying}
                            onChange={() => toggleKey(item.check_key, disabled)}
                          />
                          <div className="code-mrepo-rem-item-body">
                            <div className="code-mrepo-rem-item-head">
                              <span className="code-badge code-badge--success">safe</span>
                              <span className="code-mrepo-rem-item-title">{item.label}</span>
                              <span className="code-mrepo-rem-item-key">{item.check_key}</span>
                            </div>
                            <div className="code-mrepo-rem-diff">
                              <span className="code-mrepo-rem-val code-mrepo-rem-val--before">
                                {item.before_value || '-'}
                              </span>
                              <ArrowRight size={13} className="code-mrepo-rem-arrow" />
                              <span className="code-mrepo-rem-val code-mrepo-rem-val--target">
                                {item.target_value || '-'}
                              </span>
                            </div>
                            {item.preflight_warning && (
                              <div className="code-mrepo-rem-warning-text">
                                <AlertTriangle size={13} />
                                <span>{item.preflight_warning}</span>
                              </div>
                            )}
                          </div>
                        </label>
                      </div>
                    )
                  })}
                </div>
              </div>
            )}

            {grouped.blockingAuto.length > 0 && (
              <div className="code-mrepo-rem-section">
                <div className="code-mrepo-rem-section-header">
                  <span className="code-mrepo-rem-section-title">
                    <AlertTriangle size={15} /> 阻断类强门禁（Pre-flight 预检 + 显式确认）
                  </span>
                  <span className="code-mrepo-rem-section-hint">
                    未过预检项禁止强开，避免阻断全仓 MR 合入
                  </span>
                </div>
                <div className="code-mrepo-rem-list">
                  {grouped.blockingAuto.map((item) => {
                    const disabled = !item.preflight_passed
                    const checked = selectedSet.has(item.check_key)
                    return (
                      <div
                        key={item.check_key}
                        className={`code-mrepo-rem-row${disabled ? ' code-mrepo-rem-row--disabled' : ''}`}
                      >
                        <label className="code-mrepo-rem-check-label">
                          <input
                            type="checkbox"
                            className="code-mrepo-rem-checkbox"
                            checked={checked}
                            disabled={disabled || isApplying}
                            onChange={() => toggleKey(item.check_key, disabled)}
                          />
                          <div className="code-mrepo-rem-item-body">
                            <div className="code-mrepo-rem-item-head">
                              <span className="code-badge code-badge--warning">blocking</span>
                              <span
                                className={`code-badge ${
                                  item.preflight_passed ? 'code-badge--success' : 'code-badge--danger'
                                }`}
                              >
                                {item.preflight_passed ? 'Pre-flight 通过' : 'Pre-flight 拦截'}
                              </span>
                              <span className="code-mrepo-rem-item-title">{item.label}</span>
                              <span className="code-mrepo-rem-item-key">{item.check_key}</span>
                            </div>
                            <div className="code-mrepo-rem-diff">
                              <span className="code-mrepo-rem-val code-mrepo-rem-val--before">
                                {item.before_value || '-'}
                              </span>
                              <ArrowRight size={13} className="code-mrepo-rem-arrow" />
                              <span className="code-mrepo-rem-val code-mrepo-rem-val--target">
                                {item.target_value || '-'}
                              </span>
                            </div>
                            {item.preflight_warning && (
                              <div className="code-mrepo-rem-warning-text">
                                <AlertTriangle size={13} />
                                <span>{item.preflight_warning}</span>
                              </div>
                            )}
                          </div>
                        </label>
                      </div>
                    )
                  })}
                </div>
              </div>
            )}

            {blockingSelected && (
              <label className="code-mrepo-rem-confirm-box">
                <input
                  type="checkbox"
                  className="code-mrepo-rem-checkbox"
                  checked={ackBlocking}
                  disabled={isApplying}
                  onChange={(e) => setAckBlocking(e.target.checked)}
                />
                <span>我已明确知晓所选阻断类强门禁（blocking）的合入校验影响，并确认下发</span>
              </label>
            )}

            {grouped.guidedOrManual.length > 0 && (
              <div className="code-mrepo-rem-section">
                <div className="code-mrepo-rem-section-header">
                  <span className="code-mrepo-rem-section-title">人工 / 引导整改项（只读指引）</span>
                  <span className="code-mrepo-rem-section-hint">
                    涉及代码或架构归属决策，不可静默自动修改
                  </span>
                </div>
                <div className="code-mrepo-rem-list">
                  {grouped.guidedOrManual.map((item) => (
                    <div key={item.check_key} className="code-mrepo-rem-row">
                      <div className="code-mrepo-rem-item-body">
                        <div className="code-mrepo-rem-item-head">
                          <span className="code-badge code-badge--muted">{item.remediation_type}</span>
                          <span className="code-mrepo-rem-item-title">{item.label}</span>
                          <span className="code-mrepo-rem-item-key">{item.check_key}</span>
                        </div>
                        <div className="code-mrepo-rem-diff">
                          <span className="code-mrepo-rem-val code-mrepo-rem-val--before">
                            {item.before_value || '-'}
                          </span>
                          <ArrowRight size={13} className="code-mrepo-rem-arrow" />
                          <span className="code-mrepo-rem-val code-mrepo-rem-val--target">
                            {item.target_value || '-'}
                          </span>
                        </div>
                        {item.preflight_warning && (
                          <div className="code-mrepo-rem-warning-text">
                            <AlertTriangle size={13} />
                            <span>{item.preflight_warning}</span>
                          </div>
                        )}
                      </div>
                      {activeRepo && METADATA_GUIDE_KEYS.has(item.check_key) && (
                        <button
                          type="button"
                          onClick={() => {
                            onClose()
                            onOpenEditDrawer(activeRepo)
                          }}
                          className="btn btn-secondary btn-small"
                        >
                          <Edit3 size={12} /> 编辑元数据
                        </button>
                      )}
                      {BRANCH_GUIDE_KEYS.has(item.check_key) && (
                        <button
                          type="button"
                          onClick={() => {
                            onClose()
                            onSwitchDrawerTab('branches')
                          }}
                          className="btn btn-secondary btn-small"
                        >
                          <GitBranch size={12} /> 分支清理
                        </button>
                      )}
                    </div>
                  ))}
                </div>
              </div>
            )}
          </>
        )}
      </div>
    </Modal>
  )
}
