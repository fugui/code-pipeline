import React, { useCallback, useEffect, useRef } from 'react'
import { useLocation } from 'react-router-dom'
import { useToast } from '@code/common'
import { Eye, EyeOff, Plus, RefreshCw, Trash2 } from 'lucide-react'
import type { ManagedDrawerTab } from '../../utils/managedRepoLinkage'
import { extractRepoCreateDraftFromApproval } from '../../utils/approvalHelpers'
import { usePipelineNavigate } from '../../utils/routing'
import type { ManagedRepoApproval } from '../../types'
import type { ManagedRepository, ManagedReposProps } from './types'
import { useManagedReposData } from './hooks/useManagedReposData'
import { useManagedRepoActions } from './hooks/useManagedRepoActions'
import { GroupTreeSidebar } from './components/GroupTreeSidebar'
import { LinkageSummaryBar } from './components/LinkageSummaryBar'
import { RepoFilterToolbar } from './components/RepoFilterToolbar'
import { RepoTable } from './components/RepoTable'
import { RepoDetailDrawer } from './components/RepoDetailDrawer'
import { CreateGroupModal } from './components/CreateGroupModal'
import { CreateRepoModal } from './components/CreateRepoModal'
import { EditRepoModal } from './components/EditRepoModal'
import { BatchEditModal } from './components/BatchEditModal'
import { AclModal, CreateBranchModal, UnmergedCleanupModal } from './components/AclModal'
import { ComplianceRemediationModal } from './components/ComplianceRemediationModal'
import './ManagedRepos.css'

export const ManagedReposPage: React.FC<ManagedReposProps> = ({
  isAdmin = true,
  isEmbedded = false,
  canManageArch = false,
  apiBase,
  token,
}) => {
  const { navigateModule, navigateHost } = usePipelineNavigate()
  const location = useLocation()
  const { showToast: toast } = useToast()
  const showToast = useCallback(
    (type: 'success' | 'error' | 'warning', text: string) => {
      toast(text, type)
    },
    [toast],
  )

  const onDeepLinkOpenRef = useRef<
    ((repo: ManagedRepository, tab: ManagedDrawerTab) => void) | null
  >(null)

  const data = useManagedReposData({
    apiBase,
    token,
    isEmbedded,
    showToast,
    onDeepLinkOpenRef,
  })

  const actions = useManagedRepoActions({
    apiBase,
    token,
    isEmbedded,
    groups: data.groups,
    setGroups: data.setGroups,
    repos: data.repos,
    selectedGroup: data.selectedGroup,
    setSelectedGroup: data.setSelectedGroup,
    linkageMap: data.linkageMap,
    systemUsers: data.systemUsers,
    systemProducts: data.systemProducts,
    systemSubsystems: data.systemSubsystems,
    fetchGroups: data.fetchGroups,
    fetchRepos: data.fetchRepos,
    fetchLinkageSummary: data.fetchLinkageSummary,
    fetchArchElementsForDrawer: data.fetchArchElementsForDrawer,
    archTree: data.archTree,
    fetchArchTree: data.fetchArchTree,
    clearDeepLinkParams: data.clearDeepLinkParams,
    onComplianceReportUpdated: data.updateComplianceReportInMap,
    showToast,
  })

  onDeepLinkOpenRef.current = actions.handleOpenControlDrawer

  const openCreateDrawerRef = useRef(actions.openCreateRepoDrawer)
  openCreateDrawerRef.current = actions.openCreateRepoDrawer

  useEffect(() => {
    const state = location.state as { resubmitApproval?: ManagedRepoApproval } | null
    const resubmit = state?.resubmitApproval
    if (!resubmit || data.groups.length === 0) return
    const draft = extractRepoCreateDraftFromApproval(resubmit, data.archTree)
    openCreateDrawerRef.current(draft)
    navigateModule(location.pathname + location.search, { replace: true, state: null })
  }, [location.state, location.pathname, location.search, data.groups.length, data.archTree, navigateModule])

  useEffect(() => {
    const params = new URLSearchParams(location.search)
    const oauthResult = params.get('codehub_oauth')
    if (!oauthResult) return
    if (oauthResult === 'success') {
      showToast('success', 'CodeHub 本人身份授权成功，后续合规修复将使用本人账号执行')
    } else if (oauthResult === 'error') {
      showToast('error', 'CodeHub 身份授权未完成或已失败，请重试')
    }
    params.delete('codehub_oauth')
    const nextSearch = params.toString()
    navigateModule(`${location.pathname}${nextSearch ? `?${nextSearch}` : ''}`, { replace: true })
  }, [location.pathname, location.search, navigateModule, showToast])

  const handleNavigateBenchRepo = useCallback(
    (benchRepoId: number) => {
      navigateHost(`/admin/teams/repositories?repo_id=${benchRepoId}`)
    },
    [navigateHost],
  )

  const handleNavigateArchTree = useCallback(
    (elementId?: number) => {
      navigateHost(
        elementId ? `/admin/teams/architecture?element_id=${elementId}` : '/admin/teams/architecture',
      )
    },
    [navigateHost],
  )

  const hasActiveFilters = Boolean(
    data.repoSearchQuery ||
      data.filterProductID ||
      data.filterSubsystemID ||
      data.filterComplianceGrade ||
      data.filterFailedKey ||
      data.linkageFilter !== 'all' ||
      data.selectedGroup,
  )

  const handleResetFilters = useCallback(() => {
    data.setRepoSearchQuery('')
    data.setFilterProductID('')
    data.setFilterSubsystemID('')
    data.handleComplianceFilterChange('', '')
    data.setLinkageFilter('all')
    if (data.selectedGroup) {
      data.handleGroupSelect(null)
    } else {
      data.setCurrentPage(1)
    }
  }, [data])

  const groupPathSegments = data.selectedGroup
    ? data.selectedGroup.full_path.split('/').filter(Boolean)
    : []

  return (
    <div className={`code-split-layout${isEmbedded ? ' code-split-layout--embedded' : ''} code-mrepo-layout`}>
      <GroupTreeSidebar
        isAdmin={isAdmin}
        groups={data.groups}
        visibleGroups={data.visibleGroups}
        selectedGroup={data.selectedGroup}
        groupSearchQuery={data.groupSearchQuery}
        showHidden={data.showHidden}
        expandedGroups={data.expandedGroups}
        totalAllReposCount={data.selectedGroup === null ? data.repos.length : undefined}
        onShowHiddenChange={data.setShowHidden}
        onOpenCreateGroup={() => actions.setShowGroupModal(true)}
        onGroupSearchChange={data.setGroupSearchQuery}
        onGroupSelect={data.handleGroupSelect}
        onToggleGroupExpand={data.toggleGroupExpand}
      />

      <div className="code-split-main code-mrepo-main-col">
        {/* 当前组信息与快捷操作 */}
        <div className="code-card flex-between code-mrepo-header-card">
          <div className="code-mrepo-header-main">
            <h2 className="code-mrepo-header-title">
              {data.selectedGroup ? (
                <span className="code-mrepo-breadcrumb">
                  <button
                    type="button"
                    onClick={() => data.handleGroupSelect(null)}
                    className="code-mrepo-breadcrumb-root"
                  >
                    全部仓库
                  </button>
                  {groupPathSegments.map((seg, idx) => (
                    <React.Fragment key={`${seg}-${idx}`}>
                      <span className="code-mrepo-breadcrumb-sep">/</span>
                      <span
                        className={
                          idx === groupPathSegments.length - 1
                            ? 'code-mrepo-breadcrumb-current'
                            : 'code-mrepo-breadcrumb-seg'
                        }
                      >
                        {seg}
                      </span>
                    </React.Fragment>
                  ))}
                </span>
              ) : (
                '全部辖区被管代码仓'
              )}
              {data.selectedGroup && (
                <span
                  className={`code-badge ${data.selectedGroup.synced_at ? 'code-badge--success' : 'code-badge--danger'} code-mrepo-sync-badge`}
                >
                  {data.selectedGroup.synced_at
                    ? `已同步 (${new Date(data.selectedGroup.synced_at).toLocaleString('zh-CN', { hour12: false }).replace(/:\d{2}$/, '')})`
                    : '未同步'}
                </span>
              )}
            </h2>
            <p className="code-mrepo-header-subtitle">
              所有的代码仓创建与保护分支拉取，均受到统一策略校验和标准化下发。
            </p>
          </div>

          <div className="flex-center gap-sm code-mrepo-header-actions">
            {isAdmin && data.selectedGroup && (
              <>
                {!data.selectedGroup.parent_id ? (
                  <button
                    type="button"
                    onClick={() => actions.handleDeleteGroup(data.selectedGroup!)}
                    className="btn btn-danger code-mrepo-header-action-btn"
                    title="从系统移除根组及其辖下所有同步数据"
                  >
                    <Trash2 size={15} />
                    移除根组
                  </button>
                ) : (
                  <button
                    type="button"
                    onClick={() => actions.handleToggleGroupHide(data.selectedGroup!)}
                    className="btn btn-secondary code-mrepo-header-action-btn"
                    title={
                      data.selectedGroup.is_hidden
                        ? '取消屏蔽隐藏，使此组重新在大盘和树节点中展示'
                        : '将该组屏蔽隐藏，默认不参与展示'
                    }
                  >
                    {data.selectedGroup.is_hidden ? <Eye size={15} /> : <EyeOff size={15} />}
                    {data.selectedGroup.is_hidden ? '显示此组' : '隐藏此组'}
                  </button>
                )}
                <button
                  type="button"
                  onClick={actions.handleSyncGroup}
                  className="btn btn-secondary code-mrepo-header-action-btn"
                  title="同步当前组子树"
                  disabled={actions.isSyncingGroup}
                >
                  <RefreshCw size={15} className={actions.isSyncingGroup ? 'animate-spin' : ''} />
                  同步此组
                </button>
              </>
            )}
            <button
              type="button"
              onClick={() => actions.openCreateRepoDrawer()}
              className="btn btn-primary"
            >
              <Plus size={16} /> 申请新建代码仓
            </button>
          </div>
        </div>

        {/* 仓库列表主卡片 */}
        <div className="code-card flex-col code-mrepo-table-card">
          <RepoFilterToolbar
            isAdmin={isAdmin}
            totalItems={data.totalItems}
            filterProductID={data.filterProductID}
            filterSubsystemID={data.filterSubsystemID}
            filterComplianceGrade={data.filterComplianceGrade}
            filterFailedKey={data.filterFailedKey}
            complianceRules={data.complianceRules}
            showArchived={data.showArchived}
            repoSearchQuery={data.repoSearchQuery}
            systemProducts={data.systemProducts}
            systemSubsystems={data.systemSubsystems}
            selectedRepoIds={actions.selectedRepoIds}
            isBatchProcessing={actions.isBatchProcessing}
            summaryBar={
              <LinkageSummaryBar
                linkageStats={data.linkageStats}
                linkageFilter={data.linkageFilter}
                onSelectFilter={(key) => {
                  data.setLinkageFilter(key)
                  data.setCurrentPage(1)
                }}
              />
            }
            onProductFilterChange={(val) => {
              data.setFilterProductID(val)
              data.setFilterSubsystemID('')
              data.setCurrentPage(1)
            }}
            onSubsystemFilterChange={(val) => {
              data.setFilterSubsystemID(val)
              data.setCurrentPage(1)
            }}
            onComplianceGradeChange={(val) => {
              data.handleComplianceFilterChange(val, data.filterFailedKey)
            }}
            onFailedKeyChange={(val) => {
              data.handleComplianceFilterChange(data.filterComplianceGrade, val)
            }}
            onShowArchivedChange={(checked) => {
              data.setShowArchived(checked)
              data.fetchRepos(data.selectedGroup?.id, checked)
            }}
            onRepoSearchChange={data.setRepoSearchQuery}
            onBatchOnboard={() => actions.handleOnboardRepos(actions.selectedRepoIds)}
            onBatchOffboard={() => actions.handleOffboardRepos(actions.selectedRepoIds)}
            onOpenBatchEdit={actions.openBatchEditDrawer}
            onClearSelection={() => actions.setSelectedRepoIds([])}
          />

          <RepoTable
            isAdmin={isAdmin}
            isEmbedded={isEmbedded}
            paginatedRepos={data.paginatedRepos}
            totalItems={data.totalItems}
            hasActiveFilters={hasActiveFilters}
            hasAnyGroups={data.groups.length > 0}
            linkageMap={data.linkageMap}
            complianceMap={data.complianceMap}
            selectedRepoIds={actions.selectedRepoIds}
            busyActionRepoId={actions.busyActionRepoId}
            isAuditing={actions.isAuditing}
            sortField={data.sortField}
            sortOrder={data.sortOrder}
            onSort={data.handleSort}
            onResetFilters={handleResetFilters}
            onOpenCreateRepo={() => actions.openCreateRepoDrawer()}
            onOpenCreateGroup={() => actions.setShowGroupModal(true)}
            onToggleSelectPage={(checked) => {
              const pageIds = data.paginatedRepos.map(r => r.id)
              if (checked) {
                actions.setSelectedRepoIds(prev =>
                  Array.from(new Set([...prev, ...pageIds])).slice(0, 200),
                )
              } else {
                actions.setSelectedRepoIds(prev => prev.filter(id => !pageIds.includes(id)))
              }
            }}
            onToggleSelectRow={(repoId, checked) => {
              if (checked) {
                actions.setSelectedRepoIds(prev =>
                  prev.includes(repoId) ? prev : [...prev, repoId].slice(0, 200),
                )
              } else {
                actions.setSelectedRepoIds(prev => prev.filter(id => id !== repoId))
              }
            }}
            onNavigateBenchRepo={handleNavigateBenchRepo}
            onRetrySync={actions.handleRetrySync}
            onOnboardRepo={(repoId) => actions.handleOnboardRepos([repoId])}
            onOpenControlDrawer={actions.handleOpenControlDrawer}
            onOpenEditDrawer={actions.openEditDrawer}
            onTriggerAudit={actions.handleTriggerAudit}
            onToggleArchive={actions.handleToggleRepoArchive}
          />
        </div>
      </div>

      <RepoDetailDrawer
        activeRepo={actions.activeRepo}
        activeTab={actions.activeTab}
        branches={actions.branches}
        branchStatusFilter={actions.branchStatusFilter}
        selectedBranchNames={actions.selectedBranchNames}
        isAuditing={actions.isAuditing}
        isCleaningBranches={actions.isCleaningBranches}
        acls={actions.acls}
        linkageMap={data.linkageMap}
        isAdmin={isAdmin}
        currentUserId={data.currentUser?.id}
        isEmbedded={isEmbedded}
        canManageArch={canManageArch}
        complianceReport={actions.complianceReport}
        complianceHistory={actions.complianceHistory}
        remediationLogs={actions.remediationLogs}
        isLoadingCompliance={actions.isLoadingCompliance}
        isAuditingCompliance={actions.isAuditingCompliance}
        rollingBackLogId={actions.rollingBackLogId}
        busyActionRepoId={actions.busyActionRepoId}
        archElements={data.archElements}
        archBindMode={actions.archBindMode}
        archBindTargetId={actions.archBindTargetId}
        archBindSubdir={actions.archBindSubdir}
        archNewParentId={actions.archNewParentId}
        archNewIdentifier={actions.archNewIdentifier}
        archNewNameCn={actions.archNewNameCn}
        archNewNameEn={actions.archNewNameEn}
        archNewFdCode={actions.archNewFdCode}
        isBindingArch={actions.isBindingArch}
        onClose={actions.handleCloseControlDrawer}
        onTabChange={actions.handleDrawerTabChange}
        onBranchStatusFilterChange={(status) => {
          actions.setBranchStatusFilter(status)
          if (actions.activeRepo) {
            actions.fetchBranchAudits(actions.activeRepo.id, status)
          }
        }}
        onSelectedBranchNamesChange={actions.setSelectedBranchNames}
        onCleanupBranches={actions.handleCleanupBranches}
        onOpenCreateBranch={() => actions.setShowBranchModal(true)}
        onTriggerAudit={actions.handleTriggerAudit}
        onTriggerComplianceAudit={actions.handleTriggerComplianceAudit}
        onOpenRemediationModal={actions.handleOpenRemediationModal}
        onRollbackRemediation={actions.handleRollbackRemediation}
        onNotifyOwner={actions.handleNotifyOwner}
        onOpenAddAcl={() => actions.setShowAddAclModal(true)}
        onNavigateBenchRepo={handleNavigateBenchRepo}
        onNavigateArchTree={handleNavigateArchTree}
        onOpenEditDrawer={actions.openEditDrawer}
        onRetrySync={actions.handleRetrySync}
        onOnboardRepo={(repoId) => actions.handleOnboardRepos([repoId])}
        onOffboardRepo={(repoId) => actions.handleOffboardRepos([repoId])}
        onArchBindModeChange={actions.setArchBindMode}
        onArchBindTargetIdChange={actions.setArchBindTargetId}
        onArchBindSubdirChange={actions.setArchBindSubdir}
        onArchNewParentIdChange={actions.setArchNewParentId}
        onArchNewIdentifierChange={actions.setArchNewIdentifier}
        onArchNewNameCnChange={actions.setArchNewNameCn}
        onArchNewNameEnChange={actions.setArchNewNameEn}
        onArchNewFdCodeChange={actions.setArchNewFdCode}
        onQuickBindArchModule={actions.handleQuickBindArchModule}
      />

      <CreateGroupModal
        open={actions.showGroupModal}
        newGroupName={actions.newGroupName}
        newGroupPath={actions.newGroupPath}
        onClose={() => actions.setShowGroupModal(false)}
        onGroupNameChange={actions.setNewGroupName}
        onGroupPathChange={actions.setNewGroupPath}
        onSubmit={actions.handleCreateGroup}
      />

      <CreateRepoModal
        open={actions.showRepoModal}
        groups={data.groups}
        systemUsers={data.systemUsers}
        systemDepartments={data.systemDepartments}
        archTree={data.archTree}
        currentUser={data.currentUser}
        newRepoName={actions.newRepoName}
        newRepoGroup={actions.newRepoGroup}
        newRepoOwnerID={actions.newRepoOwnerID}
        ownerSearchQuery={actions.ownerSearchQuery}
        showOwnerDropdown={actions.showOwnerDropdown}
        newRepoDepartmentID={actions.newRepoDepartmentID}
        newRepoLanguage={actions.newRepoLanguage}
        newRepoMachineTypes={actions.newRepoMachineTypes}
        newRepoTags={actions.newRepoTags}
        newRepoDescription={actions.newRepoDescription}
        newRepoDefaultBranch={actions.newRepoDefaultBranch}
        archBindings={actions.newRepoArchBindings}
        isSubmitting={actions.isSubmittingCreateRepo}
        onClose={actions.resetRepoForm}
        onSubmit={actions.handleCreateRepo}
        onRepoNameChange={actions.setNewRepoName}
        onRepoGroupChange={actions.setNewRepoGroup}
        onRepoOwnerIDChange={actions.setNewRepoOwnerID}
        onOwnerSearchQueryChange={actions.setOwnerSearchQuery}
        onShowOwnerDropdownChange={actions.setShowOwnerDropdown}
        onRepoProductIDChange={actions.setNewRepoProductID}
        onRepoSubsystemIDChange={actions.setNewRepoSubsystemID}
        onRepoDepartmentIDChange={actions.setNewRepoDepartmentID}
        onRepoLanguageChange={actions.setNewRepoLanguage}
        onRepoMachineTypesChange={actions.setNewRepoMachineTypes}
        onRepoTagsChange={actions.setNewRepoTags}
        onRepoDescriptionChange={actions.setNewRepoDescription}
        onRepoDefaultBranchChange={actions.setNewRepoDefaultBranch}
        onArchBindingsChange={actions.setNewRepoArchBindings}
        onRefreshArchTree={data.fetchArchTree}
      />

      <EditRepoModal
        editingRepo={actions.editingRepo}
        editProductID={actions.editProductID}
        editForm={actions.editForm}
        editMemberQuery={actions.editMemberQuery}
        isSavingEdit={actions.isSavingEdit}
        systemUsers={data.systemUsers}
        systemDepartments={data.systemDepartments}
        systemProducts={data.systemProducts}
        systemSubsystems={data.systemSubsystems}
        onClose={() => actions.setEditingRepo(null)}
        onEditProductIDChange={actions.setEditProductID}
        onEditFormChange={actions.setEditForm}
        onEditMemberQueryChange={actions.setEditMemberQuery}
        onSubmit={actions.handleSaveEditRepo}
      />

      <BatchEditModal
        open={actions.showBatchEditDrawer}
        selectedCount={actions.selectedRepoIds.length}
        batchProductID={actions.batchProductID}
        batchEditForm={actions.batchEditForm}
        isSavingBatchEdit={actions.isSavingBatchEdit}
        systemUsers={data.systemUsers}
        systemDepartments={data.systemDepartments}
        systemProducts={data.systemProducts}
        systemSubsystems={data.systemSubsystems}
        onClose={() => actions.setShowBatchEditDrawer(false)}
        onBatchProductIDChange={actions.setBatchProductID}
        onBatchEditFormChange={actions.setBatchEditForm}
        onSubmit={actions.handleSaveBatchEdit}
      />

      <CreateBranchModal
        open={actions.showBranchModal}
        branchName={actions.newBranchName}
        branchSource={actions.newBranchSource}
        branchNameError={actions.branchNameError}
        isCreatingBranch={actions.isCreatingBranch}
        onClose={() => actions.setShowBranchModal(false)}
        onBranchNameChange={actions.setNewBranchName}
        onBranchSourceChange={actions.setNewBranchSource}
        onBranchNameErrorChange={actions.setBranchNameError}
        onSubmit={actions.handleCreateBranch}
      />

      <AclModal
        open={actions.showAddAclModal}
        principalType={actions.newAclPrincipalType}
        principalID={actions.newAclPrincipalID}
        principalName={actions.newAclPrincipalName}
        accessLevel={actions.newAclLevel}
        onClose={() => actions.setShowAddAclModal(false)}
        onPrincipalTypeChange={actions.setNewAclPrincipalType}
        onPrincipalIDChange={actions.setNewAclPrincipalID}
        onPrincipalNameChange={actions.setNewAclPrincipalName}
        onAccessLevelChange={actions.setNewAclLevel}
        onSubmit={actions.handleAddAcl}
      />

      <UnmergedCleanupModal
        branches={actions.unmergedCleanupModalBranches}
        confirmInput={actions.unmergedCleanupConfirmInput}
        isCleaningBranches={actions.isCleaningBranches}
        onClose={() => {
          actions.setUnmergedCleanupModalBranches(null)
          actions.setUnmergedCleanupConfirmInput('')
        }}
        onConfirmInputChange={actions.setUnmergedCleanupConfirmInput}
        onConfirm={actions.handleConfirmUnmergedCleanup}
      />

      <ComplianceRemediationModal
        open={actions.remediationModalOpen}
        activeRepo={actions.activeRepo}
        currentReport={actions.complianceReport}
        plan={actions.remediationPlan}
        executionResult={actions.remediationResult}
        isLoadingPlan={actions.isLoadingRemediationPlan}
        isApplying={actions.isApplyingRemediation}
        oauthStatus={actions.oauthStatus}
        isRevokingIdentity={actions.isRevokingOAuth}
        onClose={actions.handleCloseRemediationModal}
        onRefreshPlan={actions.handleOpenRemediationModal}
        onApply={actions.handleApplyRemediation}
        onAuthorizeIdentity={actions.handleAuthorizeCodeHubOAuth}
        onRevokeIdentity={actions.handleRevokeCodeHubOAuth}
        onOpenEditDrawer={(repo) => {
          actions.handleCloseRemediationModal()
          actions.openEditDrawer(repo)
        }}
        onSwitchDrawerTab={(tab) => {
          actions.handleCloseRemediationModal()
          actions.handleDrawerTabChange(tab)
        }}
      />
    </div>
  )
}

export const ManagedRepos = ManagedReposPage
