import React from 'react'
import { Drawer } from '@code/common'
import { ExternalLink, GitBranch, Link2, Shield, Users, X } from 'lucide-react'
import type { ManagedDrawerTab, ManagedRepoLinkageItem } from '../../../utils/managedRepoLinkage'
import type { ComplianceRemediationLog, RepoComplianceReport } from '../../../types'
import type {
  AclRecord,
  ArchElementOption,
  BranchMonitor,
  ManagedRepository,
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
  canManageArch: boolean
  complianceReport: RepoComplianceReport | null
  complianceHistory: RepoComplianceReport[]
  remediationLogs: ComplianceRemediationLog[]
  isLoadingCompliance: boolean
  isAuditingCompliance: boolean
  rollingBackLogId: number | null
  busyActionRepoId: number | null
  archElements: ArchElementOption[]
  archBindMode: 'existing' | 'create'
  archBindTargetId: number | ''
  archBindSubdir: string
  archNewParentId: number | ''
  archNewIdentifier: string
  archNewNameCn: string
  archNewNameEn: string
  archNewFdCode: string
  isBindingArch: boolean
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
  onNotifyOwner: (repoId: number, branchName: string, author: string) => void
  onOpenAddAcl: () => void
  onNavigateBenchRepo: (benchRepoId: number) => void
  onNavigateArchTree: (elementId?: number) => void
  onOpenEditDrawer: (repo: ManagedRepository) => void
  onRetrySync: (repoId: number) => void
  onOnboardRepo: (repoId: number) => void
  onOffboardRepo: (repoId: number) => void
  onArchBindModeChange: (mode: 'existing' | 'create') => void
  onArchBindTargetIdChange: (id: number | '') => void
  onArchBindSubdirChange: (val: string) => void
  onArchNewParentIdChange: (id: number | '') => void
  onArchNewIdentifierChange: (val: string) => void
  onArchNewNameCnChange: (val: string) => void
  onArchNewNameEnChange: (val: string) => void
  onArchNewFdCodeChange: (val: string) => void
  onQuickBindArchModule: (e: React.FormEvent, benchRepoId: number) => void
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
  canManageArch,
  complianceReport,
  complianceHistory,
  remediationLogs,
  isLoadingCompliance,
  isAuditingCompliance,
  rollingBackLogId,
  busyActionRepoId,
  archElements,
  archBindMode,
  archBindTargetId,
  archBindSubdir,
  archNewParentId,
  archNewIdentifier,
  archNewNameCn,
  archNewNameEn,
  archNewFdCode,
  isBindingArch,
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
  onNotifyOwner,
  onOpenAddAcl,
  onNavigateBenchRepo,
  onNavigateArchTree,
  onOpenEditDrawer,
  onRetrySync,
  onOnboardRepo,
  onOffboardRepo,
  onArchBindModeChange,
  onArchBindTargetIdChange,
  onArchBindSubdirChange,
  onArchNewParentIdChange,
  onArchNewIdentifierChange,
  onArchNewNameCnChange,
  onArchNewNameEnChange,
  onArchNewFdCodeChange,
  onQuickBindArchModule,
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
              canManageArch={canManageArch}
              busyActionRepoId={busyActionRepoId}
              archElements={archElements}
              archBindMode={archBindMode}
              archBindTargetId={archBindTargetId}
              archBindSubdir={archBindSubdir}
              archNewParentId={archNewParentId}
              archNewIdentifier={archNewIdentifier}
              archNewNameCn={archNewNameCn}
              archNewNameEn={archNewNameEn}
              archNewFdCode={archNewFdCode}
              isBindingArch={isBindingArch}
              onNavigateBenchRepo={onNavigateBenchRepo}
              onNavigateArchTree={onNavigateArchTree}
              onOpenEditDrawer={onOpenEditDrawer}
              onRetrySync={onRetrySync}
              onOnboardRepo={onOnboardRepo}
              onOffboardRepo={onOffboardRepo}
              onArchBindModeChange={onArchBindModeChange}
              onArchBindTargetIdChange={onArchBindTargetIdChange}
              onArchBindSubdirChange={onArchBindSubdirChange}
              onArchNewParentIdChange={onArchNewParentIdChange}
              onArchNewIdentifierChange={onArchNewIdentifierChange}
              onArchNewNameCnChange={onArchNewNameCnChange}
              onArchNewNameEnChange={onArchNewNameEnChange}
              onArchNewFdCodeChange={onArchNewFdCodeChange}
              onQuickBindArchModule={onQuickBindArchModule}
            />
          )}

          {activeTab === 'compliance' && (
            <DrawerComplianceTab
              activeRepo={activeRepo}
              report={complianceReport}
              history={complianceHistory}
              remediationLogs={remediationLogs}
              isLoading={isLoadingCompliance}
              isAuditing={isAuditingCompliance}
              rollingBackLogId={rollingBackLogId}
              canOperate={
                isAdmin || (!!currentUserId && activeRepo.owner_id > 0 && activeRepo.owner_id === currentUserId)
              }
              onTriggerComplianceAudit={onTriggerComplianceAudit}
              onOpenRemediationModal={onOpenRemediationModal}
              onRollbackRemediation={onRollbackRemediation}
              onOpenEditDrawer={onOpenEditDrawer}
              onSwitchTab={onTabChange}
            />
          )}
        </>
      )}
    </Drawer>
  )
}
