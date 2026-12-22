import React from 'react'
import { Drawer } from '@code/common'
import { ExternalLink, GitBranch, Link2, Shield, Users, X } from 'lucide-react'
import type { ManagedDrawerTab, ManagedRepoLinkageItem } from '../../../utils/managedRepoLinkage'
import type {
  ApprovalArchBindingItem,
  ArchTreeNodeOption,
  ComplianceExemption,
  ComplianceRemediationLog,
  RepoComplianceReport,
} from '../../../types'
import type { Department } from '@code/common'
import type {
  AclRecord,
  BranchMonitor,
  ManagedRepository,
  SystemUserOption,
} from '../types'
import { DrawerBranchesTab } from './DrawerBranchesTab'
import { DrawerAclTab } from './DrawerAclTab'
import { DrawerLinksTab } from './DrawerLinksTab'
import { DrawerComplianceTab } from './DrawerComplianceTab'

export interface RepoDetailDrawerProps {
  activeRepo: ManagedRepository | null
  activeTab: ManagedDrawerTab
  branches: BranchMonitor[]
  branchStatusFilter: string
  selectedBranchNames: string[]
  isAuditing: boolean
  isCleaningBranches: boolean
  acls: AclRecord[]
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
  onCreateComplianceExemption: (repoId: number, payload: { check_key: string; reason: string; expires_at: string }) => Promise<void>
  onRenewComplianceExemption: (repoId: number, exemptionId: number, payload: { expires_at: string; reason: string }) => Promise<void>
  onRevokeComplianceExemption: (repoId: number, exemptionId: number) => Promise<void>
  onNotifyOwner: (repoId: number, branchName: string, author: string) => void
  onOpenAddAcl: () => void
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

export const RepoDetailDrawer: React.FC<RepoDetailDrawerProps> = ({
  activeRepo,
  activeTab,
  branches,
  branchStatusFilter,
  selectedBranchNames,
  isAuditing,
  isCleaningBranches,
  acls,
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
  onCreateComplianceExemption,
  onRenewComplianceExemption,
  onRevokeComplianceExemption,
  onNotifyOwner,
  onOpenAddAcl,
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
  const mergedStale = branches.filter(b => b.status === 'merged_stale').length
  const unmergedStale = branches.filter(b => b.status === 'unmerged_stale').length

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
            <div>
              <div className="code-mrepo-drawer-meta">
                <span className="code-badge code-badge--muted code-mrepo-drawer-badge">
                  Project ID: {activeRepo.id}
                </span>
                <span className="code-mrepo-drawer-group">{activeRepo.group?.full_path}</span>
              </div>
              <h2 className="code-mrepo-drawer-title">
                仓库管控大盘:{' '}
                {activeRepo.http_url ? (
                  <a
                    href={activeRepo.http_url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="code-mrepo-drawer-link"
                    title={`点击在浏览器中打开代码仓: ${activeRepo.http_url}`}
                  >
                    <span>{activeRepo.name}</span>
                    <ExternalLink size={16} className="code-mrepo-ext-icon--lg" />
                  </a>
                ) : (
                  activeRepo.name
                )}
              </h2>
            </div>
            <button
              type="button"
              onClick={onClose}
              className="btn btn-secondary btn-small code-mrepo-drawer-close"
              title="关闭管控大盘 (或点击背景区域)"
            >
              <X size={16} />
            </button>
          </div>

          <div className="code-mrepo-stat-grid">
            <div className="glass-card code-mrepo-stat-box code-mrepo-stat-box--danger">
              <div className="code-mrepo-stat-title">未合并僵尸分支</div>
              <div className="code-mrepo-stat-num">{unmergedStale} 个</div>
            </div>
            <div className="glass-card code-mrepo-stat-box code-mrepo-stat-box--warning">
              <div className="code-mrepo-stat-title">已合并待清理</div>
              <div className="code-mrepo-stat-num">{mergedStale} 个</div>
            </div>
            <div className="glass-card code-mrepo-stat-box code-mrepo-stat-box--success">
              <div className="code-mrepo-stat-title">分支总存量</div>
              <div className="code-mrepo-stat-num">{branches.length} 个</div>
            </div>
          </div>

          <div className="code-mrepo-tabs">
            <button
              type="button"
              onClick={() => onTabChange('branches')}
              className={`code-mrepo-tab ${activeTab === 'branches' ? 'code-mrepo-tab--active' : ''}`.trim()}
            >
              <GitBranch size={14} /> 分支审计 (Audits)
            </button>
            <button
              type="button"
              onClick={() => onTabChange('acl')}
              className={`code-mrepo-tab ${activeTab === 'acl' ? 'code-mrepo-tab--active' : ''}`.trim()}
            >
              <Users size={14} /> 权限同步 (ACLs)
            </button>
            <button
              type="button"
              onClick={() => onTabChange('links')}
              className={`code-mrepo-tab ${activeTab === 'links' ? 'code-mrepo-tab--active' : ''}`.trim()}
            >
              <Link2 size={14} /> 台账与架构 ({linkageMap[String(activeRepo.id)]?.arch_modules?.length || 0})
            </button>
            <button
              type="button"
              onClick={() => onTabChange('compliance')}
              className={`code-mrepo-tab ${activeTab === 'compliance' ? 'code-mrepo-tab--active' : ''}`.trim()}
            >
              <Shield size={14} /> 合规诊断
              {complianceReport ? ` (${complianceReport.grade} · ${complianceReport.score})` : ''}
            </button>
          </div>

          {activeTab === 'branches' && (
            <DrawerBranchesTab
              activeRepo={activeRepo}
              branches={branches}
              branchStatusFilter={branchStatusFilter}
              selectedBranchNames={selectedBranchNames}
              isAuditing={isAuditing}
              isCleaningBranches={isCleaningBranches}
              onBranchStatusFilterChange={onBranchStatusFilterChange}
              onSelectedBranchNamesChange={onSelectedBranchNamesChange}
              onCleanupBranches={onCleanupBranches}
              onOpenCreateBranch={onOpenCreateBranch}
              onTriggerAudit={onTriggerAudit}
              onNotifyOwner={onNotifyOwner}
            />
          )}

          {activeTab === 'acl' && (
            <DrawerAclTab acls={acls} onOpenAddAcl={onOpenAddAcl} />
          )}

          {activeTab === 'links' && (
            <DrawerLinksTab
              activeRepo={activeRepo}
              linkage={linkageMap[String(activeRepo.id)]}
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

          {activeTab === 'compliance' && (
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
              canOperate={
                isAdmin || (!!currentUserId && activeRepo.owner_id > 0 && activeRepo.owner_id === currentUserId)
              }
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
        </>
      )}
    </Drawer>
  )
}
