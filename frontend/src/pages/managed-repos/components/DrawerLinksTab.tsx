import React from 'react'
import { DepartmentTreeSelect, type Department } from '@code/common'
import { CheckCircle2, Clock, Edit3, ExternalLink, RotateCcw, Send } from 'lucide-react'
import type { ApprovalArchBindingItem, ArchTreeNodeOption } from '../../../types'
import {
  canTriggerBenchSync,
  isBenchRepoManaged,
  type ManagedRepoLinkageItem,
} from '../../../utils/managedRepoLinkage'
import { hasExemptTag, parseTagList, toggleTagInString } from '../../../utils/governanceHelpers'
import {
  formatLastCommitTime,
  type ManagedRepository,
  type SystemUserOption,
} from '../types'
import { ArchBindingPanel } from './ArchBindingPanel'

export interface DrawerLinksTabProps {
  activeRepo: ManagedRepository
  linkage?: ManagedRepoLinkageItem
  isAdmin: boolean
  isEmbedded: boolean
  busyActionRepoId: number | null
  archTree: ArchTreeNodeOption[]
  exemptRepoTags: string[]
  systemUsers: SystemUserOption[]
  systemDepartments: Department[]
  bindArchMode: 'existing' | 'exempt'
  bindArchBindings: ApprovalArchBindingItem[]
  bindExemptTags: string
  bindExemptReason: string
  bindExemptSyncToBench: boolean
  bindOwnerId: number | ''
  bindDepartmentId: number | ''
  bindReason: string
  isSubmittingArchBind: boolean
  onNavigateBenchRepo: (benchRepoId: number) => void
  onNavigateArchTree: (elementId?: number) => void
  onNavigateApprovals: () => void
  onOpenEditDrawer: (repo: ManagedRepository) => void
  onRetrySync: (repoId: number) => void
  onOffboardRepo: (repoId: number) => void
  onRefreshArchTree: () => void
  onBindArchModeChange: (val: 'existing' | 'exempt') => void
  onBindArchBindingsChange: React.Dispatch<React.SetStateAction<ApprovalArchBindingItem[]>>
  onBindExemptTagsChange: (val: string) => void
  onBindExemptReasonChange: (val: string) => void
  onBindExemptSyncToBenchChange: (val: boolean) => void
  onBindOwnerIdChange: (val: number | '') => void
  onBindDepartmentIdChange: (val: number | '') => void
  onBindReasonChange: (val: string) => void
  onSubmitArchBindApproval: (e: React.FormEvent) => void
}

export const DrawerLinksTab: React.FC<DrawerLinksTabProps> = ({
  activeRepo,
  linkage,
  isAdmin,
  isEmbedded,
  busyActionRepoId,
  archTree,
  exemptRepoTags,
  systemUsers,
  systemDepartments,
  bindArchMode,
  bindArchBindings,
  bindExemptTags,
  bindExemptReason,
  bindExemptSyncToBench,
  bindOwnerId,
  bindDepartmentId,
  bindReason,
  isSubmittingArchBind,
  onNavigateBenchRepo,
  onNavigateArchTree,
  onNavigateApprovals,
  onOpenEditDrawer,
  onRetrySync,
  onOffboardRepo,
  onRefreshArchTree,
  onBindArchModeChange,
  onBindArchBindingsChange,
  onBindExemptTagsChange,
  onBindExemptReasonChange,
  onBindExemptSyncToBenchChange,
  onBindOwnerIdChange,
  onBindDepartmentIdChange,
  onBindReasonChange,
  onSubmitArchBindApproval,
}) => {
  const benchRepo = linkage?.bench_repo || null
  const isBenchManaged = isBenchRepoManaged(benchRepo)
  const archModules = linkage?.arch_modules || []
  const pendingApprovalId = linkage?.pending_arch_bind_approval_id
  const existingBoundIds = archModules.map(m => m.id)
  const lockedSubsystemId =
    archModules.length > 0
      ? (archTree.find(n => n.id === archModules[0].id)?.subsystem_id ??
        activeRepo.subsystem_id ??
        null)
      : null
  const showMissingMetaFields = !activeRepo.owner_id || !activeRepo.department_id
  const effectiveBindMode: 'existing' | 'exempt' =
    archModules.length > 0 ? 'existing' : bindArchMode
  const selectedExemptTagList = parseTagList(bindExemptTags)
  const canSubmit =
    effectiveBindMode === 'exempt'
      ? hasExemptTag(bindExemptTags, exemptRepoTags) && bindExemptReason.trim().length > 0
      : bindArchBindings.length > 0

  return (
    <div className="code-mrepo-tab-panel--scroll">
      {/* 区块 A：CodeBench 纳管状态与操作 */}
      <div className="code-mrepo-drawer-card">
        <div className="code-mrepo-drawer-card-header">
          <div className="code-mrepo-cell-row">
            <strong className="code-mrepo-card-heading">CodeBench 共享台账</strong>
            {activeRepo.bench_sync_status === 'failed' ? (
              <span className="code-mrepo-pill code-mrepo-pill--danger">同步失败</span>
            ) : benchRepo ? (
              benchRepo.is_active ? (
                <span className="code-mrepo-pill code-mrepo-pill--success">已纳管（活跃）</span>
              ) : benchRepo.is_archived ? (
                <span className="code-mrepo-pill code-mrepo-pill--muted">已纳管（已归档）</span>
              ) : (
                <span className="code-mrepo-pill code-mrepo-pill--muted">台账已停用</span>
              )
            ) : (
              <span className="code-mrepo-pill code-mrepo-pill--muted">未纳管</span>
            )}
            {isBenchManaged && linkage?.metadata_drift && (
              <span className="code-mrepo-pill code-mrepo-pill--warning">检测到元数据漂移</span>
            )}
          </div>
          <div className="code-mrepo-card-actions">
            {isEmbedded && benchRepo && (
              <button
                type="button"
                onClick={() => onNavigateBenchRepo(benchRepo.id)}
                className="btn btn-primary btn-small"
              >
                在 CodeBench 台账查看 <ExternalLink size={12} />
              </button>
            )}
            {isAdmin && (
              <button
                type="button"
                onClick={() => onOpenEditDrawer(activeRepo)}
                className="btn btn-secondary btn-small"
              >
                <Edit3 size={12} /> 编辑元数据
              </button>
            )}
            {isAdmin && canTriggerBenchSync(activeRepo, linkage) && (
              <button
                type="button"
                disabled={busyActionRepoId === activeRepo.id}
                onClick={() => onRetrySync(activeRepo.id)}
                className="btn btn-secondary btn-small"
              >
                <RotateCcw size={12} />{' '}
                {activeRepo.bench_sync_status === 'failed' ? '重试同步' : '立即同步'}
              </button>
            )}
            {isAdmin && benchRepo?.is_active && (
              <button
                type="button"
                disabled={busyActionRepoId === activeRepo.id}
                onClick={() => onOffboardRepo(activeRepo.id)}
                className="btn btn-danger btn-small"
              >
                取消纳管
              </button>
            )}
          </div>
        </div>

        <div className="code-mrepo-meta-grid">
          <div>
            <span className="code-mrepo-meta-label">CodeBench 台账状态</span>
            <span className="code-mrepo-meta-value">
              {benchRepo
                ? benchRepo.is_active
                  ? '活跃（自动同步）'
                  : benchRepo.is_archived
                    ? '已归档'
                    : '已停用（已取消纳管）'
                : '未纳管'}
            </span>
          </div>
          <div>
            <span className="code-mrepo-meta-label">Bench 仓库 ID / 匹配方式</span>
            <span className="code-mrepo-meta-value">
              {benchRepo ? `#${benchRepo.id} (${linkage?.match_type || 'project_id'})` : '-'}
            </span>
          </div>
          <div>
            <span className="code-mrepo-meta-label">最近同步时间</span>
            <span className="code-mrepo-meta-value">
              {activeRepo.bench_synced_at ? formatLastCommitTime(activeRepo.bench_synced_at) : '-'}
            </span>
          </div>
          <div>
            <span className="code-mrepo-meta-label">归属子系统标识</span>
            <span className="code-mrepo-meta-value">
              {benchRepo?.service_group || activeRepo.subsystem?.identifier || '-'}
            </span>
          </div>
        </div>

        {!isBenchManaged && (
          <div className="code-mrepo-hint-text">
            {benchRepo
              ? '当前 CodeBench 台账已停用；如需重新纳管并恢复自动同步，请在下方申请绑定架构模块或提交豁免纳管审批。'
              : '当前尚未纳管；请在下方申请绑定架构模块，或对公共/工具/验证仓提交豁免绑定并勾选同步纳管至 CodeBench。'}
          </div>
        )}

        {activeRepo.bench_sync_error && (
          <div className="code-mrepo-pill code-mrepo-pill--danger code-mrepo-pill--start">
            最近错误: {activeRepo.bench_sync_error}
          </div>
        )}
      </div>

      {/* 区块 B：已关联架构元素 */}
      <div className="code-mrepo-drawer-card">
        <div className="code-mrepo-drawer-card-header">
          <strong className="code-mrepo-card-heading">
            已关联架构元素 ({archModules.length})
          </strong>
        </div>

        {archModules.length === 0 ? (
          <div className="code-mrepo-card-empty">当前代码仓尚未绑定任何架构功能组或模块。</div>
        ) : (
          <div className="code-mrepo-module-list">
            {archModules.map(m => (
              <div key={m.id} className="code-mrepo-module-item">
                <div className="code-mrepo-module-info">
                  <div className="code-mrepo-cell-row">
                    <span className="code-mrepo-module-title">{m.full_path}</span>
                    <span className="code-mrepo-pill code-mrepo-pill--primary">
                      {m.type === 'group' ? '功能组' : '功能模块'}
                    </span>
                    {m.fd_code && (
                      <span className="code-mrepo-pill code-mrepo-pill--muted">{m.fd_code}</span>
                    )}
                  </div>
                  <div className="code-mrepo-module-meta">
                    <span>标识: {m.identifier}</span>
                    {m.subdirectory && <span>子目录: {m.subdirectory}</span>}
                  </div>
                </div>
                {isEmbedded && (
                  <button
                    type="button"
                    onClick={() => onNavigateArchTree(m.id)}
                    className="btn btn-secondary btn-small"
                  >
                    定位架构树 <ExternalLink size={12} />
                  </button>
                )}
              </div>
            ))}
          </div>
        )}
      </div>

      {/* 区块 C：申请架构绑定 / 豁免纳管（走审批管理中心） */}
      <div className="code-mrepo-drawer-card">
        <div className="code-mrepo-drawer-card-header">
          <strong className="code-mrepo-card-heading">申请架构绑定 / 豁免纳管</strong>
          <span className="code-mrepo-pill code-mrepo-pill--success">
            <CheckCircle2 size={11} /> 审批通过后自动生效
          </span>
        </div>

        {activeRepo.is_archived ? (
          <div className="code-mrepo-hint-text">
            已归档代码仓不支持申请绑定架构模块或豁免纳管。
          </div>
        ) : pendingApprovalId ? (
          <div className="code-mrepo-drawer-card-header">
            <div className="code-mrepo-hint-text">
              <Clock size={13} style={{ display: 'inline', verticalAlign: '-2px', marginRight: 6 }} />
              该代码仓当前存在在途架构绑定审批单 <strong>#{pendingApprovalId}</strong>，请等待审核人员核准或前往审批管理中心撤回后再提交。
            </div>
            <button
              type="button"
              onClick={onNavigateApprovals}
              className="btn btn-secondary btn-small"
            >
              前往审批管理中心
            </button>
          </div>
        ) : (
          <form onSubmit={onSubmitArchBindApproval} className="code-mrepo-form--compact">
            {archModules.length === 0 && (
              <div className="code-mrepo-field-group">
                <label className="code-mrepo-label">纳管策略</label>
                <div className="code-mrepo-radio-row">
                  <label className="code-mrepo-radio-label">
                    <input
                      type="radio"
                      name="existingRepoArchBindMode"
                      value="existing"
                      checked={effectiveBindMode === 'existing'}
                      onChange={() => onBindArchModeChange('existing')}
                    />
                    <span className="code-mrepo-radio-main">绑定已有架构元素</span>
                    <span className="code-mrepo-radio-sub">(标准业务仓推荐)</span>
                  </label>
                  <label className="code-mrepo-radio-label">
                    <input
                      type="radio"
                      name="existingRepoArchBindMode"
                      value="exempt"
                      checked={effectiveBindMode === 'exempt'}
                      onChange={() => onBindArchModeChange('exempt')}
                    />
                    <span className="code-mrepo-radio-main">公共 / 工具 / 验证仓豁免绑定</span>
                    <span className="code-mrepo-radio-sub">(免绑架构元素)</span>
                  </label>
                </div>
              </div>
            )}

            {effectiveBindMode === 'exempt' ? (
              <div className="code-mrepo-drawer-card">
                <div className="code-mrepo-hint-text">
                  提交后将进入审批管理中心；核准后自动合并写入豁免标签并按需纳管至 CodeBench 共享台账（治理四象限归入「豁免打标」，不计入绑定率分母）。
                </div>
                <div className="code-mrepo-field-group">
                  <label className="code-mrepo-label">
                    选择标准豁免标签（至少选 1 项，审批通过后合并写入仓库 TAG） <span className="code-mrepo-required">*</span>
                  </label>
                  <div className="code-mrepo-machine-box">
                    {exemptRepoTags.map(tag => {
                      const active = selectedExemptTagList.some(
                        t => t.toLowerCase() === tag.toLowerCase(),
                      )
                      return (
                        <button
                          key={tag}
                          type="button"
                          onClick={() => onBindExemptTagsChange(toggleTagInString(bindExemptTags, tag))}
                          className={`btn btn-small ${active ? 'btn-primary' : 'btn-secondary'}`}
                        >
                          {tag}
                        </button>
                      )
                    })}
                  </div>
                </div>
                <div className="code-mrepo-field-group">
                  <label className="code-mrepo-label">
                    豁免理由 <span className="code-mrepo-required">*</span>
                  </label>
                  <textarea
                    rows={2}
                    required
                    placeholder="请说明仓库用途（例如：跨部门公共构建脚本 / 接口定义 / 架构文档仓，不强绑具体 FG/FM）"
                    value={bindExemptReason}
                    onChange={(e) => onBindExemptReasonChange(e.target.value)}
                    className="code-textarea w-full"
                  />
                </div>
                {isBenchManaged ? (
                  <div className="code-mrepo-hint-text">
                    当前仓库已在 CodeBench 纳管，审批通过后将保持在管并自动同步状态。
                  </div>
                ) : (
                  <label className="code-mrepo-drawer-card code-mrepo-sync-card">
                    <input
                      type="checkbox"
                      checked={bindExemptSyncToBench}
                      onChange={(e) => onBindExemptSyncToBenchChange(e.target.checked)}
                      className="code-mrepo-checkbox-auto"
                    />
                    <div className="code-mrepo-sync-card-text">
                      <span className="code-mrepo-sync-card-title">
                        同时同步纳管至 CodeBench 共享台账（推荐）
                      </span>
                      <span className="code-mrepo-sync-card-desc">
                        无需绑定架构元素，纳管后可正常接入 CodeShield 安全扫描与台账检索
                      </span>
                    </div>
                  </label>
                )}
              </div>
            ) : (
              <>
                <div className="code-mrepo-hint-text">
                  仅支持绑定架构师已创建的架构元素；提交后将进入审批管理中心，审核通过后自动完成绑定与 CodeBench 台账纳管。
                </div>

                <ArchBindingPanel
                  archTree={archTree}
                  archBindings={bindArchBindings}
                  onArchBindingsChange={onBindArchBindingsChange}
                  onRefreshArchTree={onRefreshArchTree}
                  existingBoundIds={existingBoundIds}
                  lockedSubsystemId={lockedSubsystemId}
                  title="选择要绑定的架构元素"
                  hint="仅支持绑定已有节点；同仓累计最多 20 项且须归属同一子系统"
                  showArchManageLink={false}
                  resetKey={activeRepo.id}
                />
              </>
            )}

            {showMissingMetaFields && (
              <div className="code-mrepo-form-grid-2">
                {!activeRepo.owner_id && (
                  <div className="code-mrepo-field-group">
                    <label className="code-mrepo-field-label">补全责任人（可选）</label>
                    <select
                      value={bindOwnerId}
                      onChange={(e) =>
                        onBindOwnerIdChange(e.target.value ? Number(e.target.value) : '')
                      }
                      className="code-select w-full"
                    >
                      <option value="">暂不补全责任人...</option>
                      {systemUsers.map(u => (
                        <option key={u.id} value={u.id}>
                          {u.name} ({u.employee_id || u.username || u.id})
                        </option>
                      ))}
                    </select>
                  </div>
                )}
                {!activeRepo.department_id && (
                  <div className="code-mrepo-field-group">
                    <label className="code-mrepo-field-label">补全所属部门（可选）</label>
                    <DepartmentTreeSelect
                      departments={systemDepartments}
                      value={bindDepartmentId === '' ? null : bindDepartmentId}
                      onChange={(val) => onBindDepartmentIdChange(val ?? '')}
                      placeholder="可选补全所属部门..."
                      allowClear
                    />
                  </div>
                )}
              </div>
            )}

            <div className="code-mrepo-field-group">
              <label className="code-mrepo-field-label">申请原因说明（可选）</label>
              <textarea
                rows={2}
                placeholder={
                  effectiveBindMode === 'exempt'
                    ? '可补充说明豁免审批背景或 CodeShield 扫描需求...'
                    : '请简述绑定架构模块的业务背景或子目录分工...'
                }
                value={bindReason}
                onChange={(e) => onBindReasonChange(e.target.value)}
                className="code-textarea w-full"
              />
            </div>

            <div className="code-mrepo-form-actions--end">
              <button
                type="submit"
                disabled={isSubmittingArchBind || !canSubmit}
                className="btn btn-primary btn-small"
              >
                <Send size={12} />{' '}
                {isSubmittingArchBind
                  ? '提交中...'
                  : effectiveBindMode === 'exempt'
                    ? '提交豁免纳管申请'
                    : '提交绑定申请'}
              </button>
            </div>
          </form>
        )}
      </div>
    </div>
  )
}
