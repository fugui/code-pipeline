import React from 'react'
import { DepartmentTreeSelect, type Department } from '@code/common'
import { CheckCircle2, Clock, Edit3, ExternalLink, RotateCcw, Send } from 'lucide-react'
import type { ApprovalArchBindingItem, ArchTreeNodeOption } from '../../../types'
import type { ManagedRepoLinkageItem } from '../../../utils/managedRepoLinkage'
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
  systemUsers: SystemUserOption[]
  systemDepartments: Department[]
  bindArchBindings: ApprovalArchBindingItem[]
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
  onBindArchBindingsChange: React.Dispatch<React.SetStateAction<ApprovalArchBindingItem[]>>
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
  systemUsers,
  systemDepartments,
  bindArchBindings,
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
  onBindArchBindingsChange,
  onBindOwnerIdChange,
  onBindDepartmentIdChange,
  onBindReasonChange,
  onSubmitArchBindApproval,
}) => {
  const benchRepo = linkage?.bench_repo || null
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
              <span className="code-mrepo-pill code-mrepo-pill--success">
                {benchRepo.is_active ? '已纳管（活跃）' : '已纳管（台账已停用）'}
              </span>
            ) : (
              <span className="code-mrepo-pill code-mrepo-pill--muted">未纳管</span>
            )}
            {linkage?.metadata_drift && (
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
            {isAdmin &&
              activeRepo.sync_to_bench &&
              (!benchRepo || activeRepo.bench_sync_status === 'failed' || linkage?.metadata_drift) && (
                <button
                  type="button"
                  disabled={busyActionRepoId === activeRepo.id}
                  onClick={() => onRetrySync(activeRepo.id)}
                  className="btn btn-secondary btn-small"
                >
                  <RotateCcw size={12} /> 重试同步
                </button>
              )}
            {isAdmin && activeRepo.sync_to_bench && (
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
            <span className="code-mrepo-meta-label">单向同步开关</span>
            <span className="code-mrepo-meta-value">
              {activeRepo.sync_to_bench ? '已开启' : '未开启'}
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

        {!activeRepo.sync_to_bench && !benchRepo && (
          <div className="code-mrepo-hint-text">
            当前尚未纳管；请在下方申请绑定架构模块，审批通过后将自动纳管至 CodeBench 共享台账。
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

      {/* 区块 C：申请绑定架构模块（走审批管理中心，审批通过后自动纳管） */}
      <div className="code-mrepo-drawer-card">
        <div className="code-mrepo-drawer-card-header">
          <strong className="code-mrepo-card-heading">申请绑定架构模块</strong>
          <span className="code-mrepo-pill code-mrepo-pill--success">
            <CheckCircle2 size={11} /> 审批通过后自动纳管至 CodeBench
          </span>
        </div>

        {activeRepo.is_archived ? (
          <div className="code-mrepo-hint-text">
            已归档代码仓不支持申请绑定架构模块。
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
                placeholder="请简述绑定架构模块的业务背景或子目录分工..."
                value={bindReason}
                onChange={(e) => onBindReasonChange(e.target.value)}
                className="code-textarea w-full"
              />
            </div>

            <div className="code-mrepo-form-actions--end">
              <button
                type="submit"
                disabled={isSubmittingArchBind || bindArchBindings.length === 0}
                className="btn btn-primary btn-small"
              >
                <Send size={12} /> {isSubmittingArchBind ? '提交中...' : '提交绑定申请'}
              </button>
            </div>
          </form>
        )}
      </div>
    </div>
  )
}
