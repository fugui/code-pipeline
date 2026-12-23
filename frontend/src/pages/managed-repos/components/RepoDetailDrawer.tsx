import React from 'react'
import { Drawer, getDepartmentDisplayPath, getShortDepartmentPath, type Department } from '@code/common'
import {
  Archive,
  ExternalLink,
  GitBranch,
  Link2,
  RotateCcw,
  Settings,
  Shield,
  Users,
  X,
} from 'lucide-react'
import type {
  EditManagedRepoForm,
  ManagedDrawerTab,
  ManagedRepoLinkageItem,
} from '../../../utils/managedRepoLinkage'
import { findMatchedExemptTag } from '../../../utils/governanceHelpers'
import { getComplianceGradeTone } from '../../../utils/complianceHelpers'
import { ExternalRepoLink } from '../../../components/RepoExternalLink'
import { deriveGroupWebUrl, normalizeRepoWebUrl } from '../../../utils/repoLinks'
import type {
  ApprovalArchBindingItem,
  ArchTreeNodeOption,
  CodeHubOAuthStatus,
  ComplianceExemption,
  ComplianceRemediationLog,
  RepoComplianceReport,
} from '../../../types'
import {
  formatLastCommitTime,
  type BranchMonitor,
  type ManagedRepoMembersResponse,
  type ManagedRepository,
  type SystemProductOption,
  type SystemSubsystemOption,
  type SystemUserOption,
} from '../types'
import { DrawerBranchesTab } from './DrawerBranchesTab'
import { DrawerAclTab } from './DrawerAclTab'
import { DrawerLinksTab } from './DrawerLinksTab'
import { DrawerComplianceTab } from './DrawerComplianceTab'
import { DrawerSettingsTab } from './DrawerSettingsTab'
import { RepoOAuthBanner } from './RepoOAuthBanner'

export interface RepoDetailDrawerProps {
  activeRepo: ManagedRepository | null
  activeTab: ManagedDrawerTab
  branches: BranchMonitor[]
  branchStatusFilter: string
  selectedBranchNames: string[]
  auditingRepoId: number | null
  isCleaningBranches: boolean
  repoMembers: ManagedRepoMembersResponse | null
  isLoadingRepoMembers: boolean
  repoMembersError: string
  linkageMap: Record<string, ManagedRepoLinkageItem>
  isAdmin: boolean
  currentUserId?: number
  isEmbedded: boolean
  complianceReport: RepoComplianceReport | null
  complianceHistory: RepoComplianceReport[]
  remediationLogs: ComplianceRemediationLog[]
  complianceExemptions: ComplianceExemption[]
  isLoadingCompliance: boolean
  isAuditingCompliance: boolean
  rollingBackLogId: number | null
  oauthStatus: CodeHubOAuthStatus | null
  isRevokingIdentity: boolean
  busyActionRepoId: number | null
  archTree: ArchTreeNodeOption[]
  exemptRepoTags: string[]
  systemUsers: SystemUserOption[]
  systemDepartments: Department[]
  systemProducts: SystemProductOption[]
  systemSubsystems: SystemSubsystemOption[]
  editProductID: number | ''
  editForm: EditManagedRepoForm
  editMemberQuery: string
  isSavingEdit: boolean
  bindArchMode: 'existing' | 'exempt'
  bindArchBindings: ApprovalArchBindingItem[]
  bindExemptTags: string
  bindExemptReason: string
  bindExemptSyncToBench: boolean
  bindOwnerId: number | ''
  bindDepartmentId: number | ''
  bindReason: string
  isSubmittingArchBind: boolean
  onClose: () => void
  onTabChange: (tab: ManagedDrawerTab) => void
  onBranchStatusFilterChange: (status: string) => void
  onSelectedBranchNamesChange: React.Dispatch<React.SetStateAction<string[]>>
  onCleanupBranches: (branchNames: string[]) => void
  onOpenCreateBranch: () => void
  onTriggerAudit: (repoId: number) => void
  onTriggerComplianceAudit: (repoId: number) => void
  onOpenRemediationModal: (repoId: number) => void
  onRollbackRemediation: (repoId: number, log: ComplianceRemediationLog) => void
  onAuthorizeIdentity: (repoPath?: string) => void
  onRevokeIdentity: (repoPath?: string) => void
  onCreateComplianceExemption: (repoId: number, payload: { check_key: string; reason: string; expires_at: string }) => Promise<void>
  onRenewComplianceExemption: (repoId: number, exemptionId: number, payload: { expires_at: string; reason: string }) => Promise<void>
  onRevokeComplianceExemption: (repoId: number, exemptionId: number) => Promise<void>
  onNotifyOwner: (repoId: number, branchName: string, author: string) => void
  onRefreshRepoMembers: () => void
  onNavigateBenchRepo: (benchRepoId: number) => void
  onNavigateArchTree: (elementId?: number) => void
  onNavigateApprovals: () => void
  onOpenEditDrawer: (repo: ManagedRepository) => void
  onToggleArchive: (repo: ManagedRepository) => void
  onRetrySync: (repoId: number) => void
  onOffboardRepo: (repoId: number) => void
  onRefreshArchTree: () => void
  onEditProductIDChange: (val: number | '') => void
  onEditFormChange: React.Dispatch<React.SetStateAction<EditManagedRepoForm>>
  onEditMemberQueryChange: (val: string) => void
  onResetEditForm: () => void
  onSubmitEditRepo: (e: React.FormEvent) => void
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

export const RepoDetailDrawer: React.FC<RepoDetailDrawerProps> = ({
  activeRepo,
  activeTab,
  branches,
  branchStatusFilter,
  selectedBranchNames,
  auditingRepoId,
  isCleaningBranches,
  repoMembers,
  isLoadingRepoMembers,
  repoMembersError,
  linkageMap,
  isAdmin,
  currentUserId,
  isEmbedded,
  complianceReport,
  complianceHistory,
  remediationLogs,
  complianceExemptions,
  isLoadingCompliance,
  isAuditingCompliance,
  rollingBackLogId,
  oauthStatus,
  isRevokingIdentity,
  busyActionRepoId,
  archTree,
  exemptRepoTags,
  systemUsers,
  systemDepartments,
  systemProducts,
  systemSubsystems,
  editProductID,
  editForm,
  editMemberQuery,
  isSavingEdit,
  bindArchMode,
  bindArchBindings,
  bindExemptTags,
  bindExemptReason,
  bindExemptSyncToBench,
  bindOwnerId,
  bindDepartmentId,
  bindReason,
  isSubmittingArchBind,
  onClose,
  onTabChange,
  onBranchStatusFilterChange,
  onSelectedBranchNamesChange,
  onCleanupBranches,
  onOpenCreateBranch,
  onTriggerAudit,
  onTriggerComplianceAudit,
  onOpenRemediationModal,
  onRollbackRemediation,
  onAuthorizeIdentity,
  onRevokeIdentity,
  onCreateComplianceExemption,
  onRenewComplianceExemption,
  onRevokeComplianceExemption,
  onNotifyOwner,
  onRefreshRepoMembers,
  onNavigateBenchRepo,
  onNavigateArchTree,
  onNavigateApprovals,
  onOpenEditDrawer,
  onToggleArchive,
  onRetrySync,
  onOffboardRepo,
  onRefreshArchTree,
  onEditProductIDChange,
  onEditFormChange,
  onEditMemberQueryChange,
  onResetEditForm,
  onSubmitEditRepo,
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
  const linkage = activeRepo ? linkageMap[String(activeRepo.id)] : undefined
  const benchRepo = linkage?.bench_repo || null
  const archModules = linkage?.arch_modules || []
  const matchedExemptTag = activeRepo
    ? findMatchedExemptTag(activeRepo.tags || '', exemptRepoTags)
    : null
  const isOwner = Boolean(
    activeRepo && currentUserId && activeRepo.owner_id > 0 && activeRepo.owner_id === currentUserId,
  )
  const canOperateCompliance = isAdmin || isOwner
  const canRequestArchive = Boolean(activeRepo && !activeRepo.is_archived && (isAdmin || isOwner))
  const canRestoreArchive = Boolean(activeRepo && activeRepo.is_archived && isAdmin)
  const zombieCount = branches.filter(b => b.status === 'unmerged_stale').length
  const effectiveTab: ManagedDrawerTab =
    activeTab === 'settings' && !isAdmin ? 'links' : activeTab

  return (
    <Drawer
      open={!!activeRepo}
      onClose={onClose}
      width="min(1040px, 94vw)"
      showCloseButton={false}
      className="code-mrepo-control-drawer"
    >
      {activeRepo && (
        <>
          <div className="code-mrepo-drawer-header">
            <div className="code-mrepo-drawer-heading-col">
              <div className="code-mrepo-drawer-meta">
                <span className="code-badge code-badge--muted code-mrepo-drawer-badge">
                  #{activeRepo.id}
                </span>
                <span className="code-mrepo-drawer-group">
                  <ExternalRepoLink
                    href={deriveGroupWebUrl(activeRepo.http_url, activeRepo.ssh_url)}
                    label={activeRepo.group?.full_path || 'Default'}
                    variant="muted"
                    iconSize={11}
                  />
                </span>
                {activeRepo.is_archived && (
                  <span className="code-mrepo-tag-badge code-mrepo-tag-badge--archived">已归档</span>
                )}
              </div>
              <h2 className="code-mrepo-drawer-title">
                {(() => {
                  const repoWebUrl = normalizeRepoWebUrl(activeRepo.http_url, activeRepo.ssh_url)
                  return repoWebUrl ? (
                    <a
                      href={repoWebUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="code-mrepo-drawer-link"
                      title={`点击在浏览器中打开代码仓: ${repoWebUrl}`}
                    >
                      <span>{activeRepo.name}</span>
                      <ExternalLink size={16} className="code-mrepo-ext-icon--lg" />
                    </a>
                  ) : (
                    activeRepo.name
                  )
                })()}
              </h2>
            </div>

            <div className="code-mrepo-drawer-header-actions">
              {canRequestArchive && (
                <button
                  type="button"
                  onClick={() => onToggleArchive(activeRepo)}
                  className="btn btn-secondary btn-small code-mrepo-archive-btn"
                  title="发起 R2 归档审批单"
                >
                  <Archive size={13} /> 发起归档
                </button>
              )}
              {canRestoreArchive && (
                <button
                  type="button"
                  onClick={() => onToggleArchive(activeRepo)}
                  className="btn btn-secondary btn-small code-mrepo-archive-btn--archived"
                  title="恢复归档至活跃纳管状态"
                >
                  <RotateCcw size={13} /> 恢复归档
                </button>
              )}
              <button
                type="button"
                onClick={onClose}
                className="btn btn-secondary btn-small code-mrepo-drawer-close"
                title="关闭管控工作台 (或点击背景区域)"
              >
                <X size={16} />
              </button>
            </div>
          </div>

          {/* 紧凑单仓摘要条（替代原重复的三张分支大卡片） */}
          <div className="code-mrepo-drawer-summary">
            <div className="code-mrepo-drawer-summary-item">
              <span className="code-mrepo-meta-label">责任人</span>
              <span className="code-mrepo-meta-value">
                {activeRepo.owner ? activeRepo.owner.name || activeRepo.owner.username : '未指定'}
              </span>
            </div>
            <div className="code-mrepo-drawer-summary-item">
              <span className="code-mrepo-meta-label">归属部门</span>
              <span
                className="code-mrepo-meta-value"
                title={activeRepo.department ? getDepartmentDisplayPath(activeRepo.department) : undefined}
              >
                {activeRepo.department
                  ? getShortDepartmentPath(getDepartmentDisplayPath(activeRepo.department), 2)
                  : '未分配'}
              </span>
            </div>
            <div className="code-mrepo-drawer-summary-item">
              <span className="code-mrepo-meta-label">纳管状态</span>
              <span className="code-mrepo-meta-value">
                {activeRepo.bench_sync_status === 'failed' ? (
                  <span className="code-mrepo-pill code-mrepo-pill--danger">同步失败</span>
                ) : benchRepo ? (
                  benchRepo.is_active ? (
                    <span className="code-mrepo-pill code-mrepo-pill--success">已纳管</span>
                  ) : benchRepo.is_archived ? (
                    <span className="code-mrepo-pill code-mrepo-pill--muted">台账已归档</span>
                  ) : (
                    <span className="code-mrepo-pill code-mrepo-pill--muted">台账已停用</span>
                  )
                ) : (
                  <span className="code-mrepo-pill code-mrepo-pill--muted">未纳管</span>
                )}
              </span>
            </div>
            <div className="code-mrepo-drawer-summary-item">
              <span className="code-mrepo-meta-label">架构 / 豁免</span>
              <span className="code-mrepo-meta-value">
                {archModules.length > 0 ? (
                  <span className="code-mrepo-pill code-mrepo-pill--primary">
                    已绑 {archModules.length} 模块
                  </span>
                ) : matchedExemptTag ? (
                  <span className="code-mrepo-pill code-mrepo-pill--info" title={activeRepo.tags}>
                    已豁免 · {matchedExemptTag}
                  </span>
                ) : (
                  <span className="code-mrepo-pill code-mrepo-pill--muted">未绑架构</span>
                )}
              </span>
            </div>
            <div className="code-mrepo-drawer-summary-item">
              <span className="code-mrepo-meta-label">合规等级</span>
              <span className="code-mrepo-meta-value">
                {complianceReport ? (
                  <span className={`code-mrepo-compliance-btn code-mrepo-compliance-btn--${getComplianceGradeTone(complianceReport.grade)}`}>
                    <span className="code-mrepo-compliance-grade">{complianceReport.grade}</span>
                    <span>{complianceReport.score}分</span>
                  </span>
                ) : (
                  <span className="code-mrepo-pill code-mrepo-pill--muted">未巡检</span>
                )}
              </span>
            </div>
            <div className="code-mrepo-drawer-summary-item">
              <span className="code-mrepo-meta-label">最新提交</span>
              <span className="code-mrepo-meta-value">
                {formatLastCommitTime(activeRepo.last_commit_time)}
              </span>
            </div>
          </div>

          <div className="code-mrepo-tabs">
            <button
              type="button"
              onClick={() => onTabChange('links')}
              className={`code-mrepo-tab ${effectiveTab === 'links' ? 'code-mrepo-tab--active' : ''}`.trim()}
            >
              <Link2 size={14} /> 台账与架构 ({archModules.length > 0 ? archModules.length : matchedExemptTag ? '豁免' : 0})
            </button>
            <button
              type="button"
              onClick={() => onTabChange('branches')}
              className={`code-mrepo-tab ${effectiveTab === 'branches' ? 'code-mrepo-tab--active' : ''}`.trim()}
            >
              <GitBranch size={14} /> 分支审计 ({branches.length}{zombieCount > 0 ? ` · 僵${zombieCount}` : ''})
            </button>
            <button
              type="button"
              onClick={() => onTabChange('compliance')}
              className={`code-mrepo-tab ${effectiveTab === 'compliance' ? 'code-mrepo-tab--active' : ''}`.trim()}
            >
              <Shield size={14} /> 合规诊断
              {complianceReport ? ` (${complianceReport.grade} · ${complianceReport.score})` : ''}
            </button>
            <button
              type="button"
              onClick={() => onTabChange('acl')}
              className={`code-mrepo-tab ${effectiveTab === 'acl' ? 'code-mrepo-tab--active' : ''}`.trim()}
            >
              <Users size={14} /> 成员与权限
              {repoMembers?.repo_id === activeRepo.id ? ` (${repoMembers.summary.total})` : ''}
            </button>
            {isAdmin && (
              <button
                type="button"
                onClick={() => onTabChange('settings')}
                className={`code-mrepo-tab ${effectiveTab === 'settings' ? 'code-mrepo-tab--active' : ''}`.trim()}
              >
                <Settings size={14} /> 基本信息
              </button>
            )}
          </div>

          {(effectiveTab === 'compliance' || effectiveTab === 'branches' || effectiveTab === 'acl') && (
            <RepoOAuthBanner
              activeRepo={activeRepo}
              oauthStatus={oauthStatus}
              isRevokingIdentity={isRevokingIdentity}
              onAuthorizeIdentity={onAuthorizeIdentity}
              onRevokeIdentity={onRevokeIdentity}
            />
          )}

          {effectiveTab === 'branches' && (
            <DrawerBranchesTab
              activeRepo={activeRepo}
              branches={branches}
              branchStatusFilter={branchStatusFilter}
              selectedBranchNames={selectedBranchNames}
              isAuditing={auditingRepoId === activeRepo.id}
              isCleaningBranches={isCleaningBranches}
              onBranchStatusFilterChange={onBranchStatusFilterChange}
              onSelectedBranchNamesChange={onSelectedBranchNamesChange}
              onCleanupBranches={onCleanupBranches}
              onOpenCreateBranch={onOpenCreateBranch}
              onTriggerAudit={onTriggerAudit}
              onNotifyOwner={onNotifyOwner}
            />
          )}

          {effectiveTab === 'acl' && (
            <DrawerAclTab
              membersData={repoMembers?.repo_id === activeRepo.id ? repoMembers : null}
              isLoading={isLoadingRepoMembers}
              error={repoMembersError}
              onRefresh={onRefreshRepoMembers}
            />
          )}

          {effectiveTab === 'links' && (
            <DrawerLinksTab
              activeRepo={activeRepo}
              linkage={linkage}
              isAdmin={isAdmin}
              isEmbedded={isEmbedded}
              busyActionRepoId={busyActionRepoId}
              archTree={archTree}
              exemptRepoTags={exemptRepoTags}
              systemUsers={systemUsers}
              systemDepartments={systemDepartments}
              bindArchMode={bindArchMode}
              bindArchBindings={bindArchBindings}
              bindExemptTags={bindExemptTags}
              bindExemptReason={bindExemptReason}
              bindExemptSyncToBench={bindExemptSyncToBench}
              bindOwnerId={bindOwnerId}
              bindDepartmentId={bindDepartmentId}
              bindReason={bindReason}
              isSubmittingArchBind={isSubmittingArchBind}
              onNavigateBenchRepo={onNavigateBenchRepo}
              onNavigateArchTree={onNavigateArchTree}
              onNavigateApprovals={onNavigateApprovals}
              onOpenEditDrawer={onOpenEditDrawer}
              onRetrySync={onRetrySync}
              onOffboardRepo={onOffboardRepo}
              onRefreshArchTree={onRefreshArchTree}
              onBindArchModeChange={onBindArchModeChange}
              onBindArchBindingsChange={onBindArchBindingsChange}
              onBindExemptTagsChange={onBindExemptTagsChange}
              onBindExemptReasonChange={onBindExemptReasonChange}
              onBindExemptSyncToBenchChange={onBindExemptSyncToBenchChange}
              onBindOwnerIdChange={onBindOwnerIdChange}
              onBindDepartmentIdChange={onBindDepartmentIdChange}
              onBindReasonChange={onBindReasonChange}
              onSubmitArchBindApproval={onSubmitArchBindApproval}
            />
          )}

          {effectiveTab === 'compliance' && (
            <DrawerComplianceTab
              activeRepo={activeRepo}
              report={complianceReport}
              history={complianceHistory}
              remediationLogs={remediationLogs}
              exemptions={complianceExemptions}
              isLoading={isLoadingCompliance}
              isAuditing={isAuditingCompliance}
              rollingBackLogId={rollingBackLogId}
              isAdmin={isAdmin}
              canOperate={canOperateCompliance}
              oauthEnabled={oauthStatus?.enabled === true}
              onTriggerComplianceAudit={onTriggerComplianceAudit}
              onOpenRemediationModal={onOpenRemediationModal}
              onRollbackRemediation={onRollbackRemediation}
              onCreateExemption={onCreateComplianceExemption}
              onRenewExemption={onRenewComplianceExemption}
              onRevokeExemption={onRevokeComplianceExemption}
              onOpenEditDrawer={onOpenEditDrawer}
              onSwitchTab={onTabChange}
            />
          )}

          {effectiveTab === 'settings' && isAdmin && (
            <DrawerSettingsTab
              linkage={linkage}
              editProductID={editProductID}
              editForm={editForm}
              editMemberQuery={editMemberQuery}
              isSavingEdit={isSavingEdit}
              systemUsers={systemUsers}
              systemDepartments={systemDepartments}
              systemProducts={systemProducts}
              systemSubsystems={systemSubsystems}
              exemptRepoTags={exemptRepoTags}
              onEditProductIDChange={onEditProductIDChange}
              onEditFormChange={onEditFormChange}
              onEditMemberQueryChange={onEditMemberQueryChange}
              onReset={onResetEditForm}
              onSubmit={onSubmitEditRepo}
            />
          )}
        </>
      )}
    </Drawer>
  )
}
