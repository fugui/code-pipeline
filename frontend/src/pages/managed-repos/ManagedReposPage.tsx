import React, { useCallback, useEffect, useRef } from 'react'
import { useLocation } from 'react-router-dom'
import { Modal, useToast } from '@code/common'
import { Eye, EyeOff, Plus, RefreshCw, Trash2 } from 'lucide-react'
import type { ManagedDrawerTab } from '../../utils/managedRepoLinkage'
import { extractRepoCreateDraftFromApproval } from '../../utils/approvalHelpers'
import { usePipelineNavigate } from '../../utils/routing'
import type { ManagedRepoApproval } from '../../types'
import type { RepoNameMatchItem } from '../../api/managedRepos'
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
import { BatchEditModal } from './components/BatchEditModal'
import { ActionDropdownMenu, type ActionDropdownItem } from './components/ActionDropdownMenu'
import { CreateBranchModal, UnmergedCleanupModal } from './components/AclModal'
import { ComplianceRemediationModal } from './components/ComplianceRemediationModal'
import './ManagedRepos.css'

export const ManagedReposPage: React.FC<ManagedReposProps> = ({
  isAdmin = true,
  isEmbedded = false,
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
    showToast,
    onDeepLinkOpenRef,
  })

  const actions = useManagedRepoActions({
    apiBase,
    token,
    groups: data.groups,
    setGroups: data.setGroups,
    repos: data.repos,
    selectedGroup: data.selectedGroup,
    setSelectedGroup: data.setSelectedGroup,
    linkageMap: data.linkageMap,
    systemUsers: data.systemUsers,
    systemProducts: data.systemProducts,
    systemSubsystems: data.systemSubsystems,
    exemptRepoTags: data.exemptRepoTags,
    fetchGroups: data.fetchGroups,
    fetchRepos: data.fetchRepos,
    fetchLinkageSummary: data.fetchLinkageSummary,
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

  const fetchOAuthStatusRef = useRef(actions.fetchOAuthStatus)
  fetchOAuthStatusRef.current = actions.fetchOAuthStatus

  useEffect(() => {
    const params = new URLSearchParams(location.search)
    const oauthResult = params.get('codehub_oauth')
    if (!oauthResult) return
    if (oauthResult === 'success') {
      void fetchOAuthStatusRef.current()
      showToast('success', 'CodeHub 本人身份授权成功，后续该仓诊断、修复与分支/成员操作将优先使用本人账号执行')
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

  const handleNavigateApprovals = useCallback(() => {
    navigateModule('/managed-repos/approvals')
  }, [navigateModule])

  const handleOpenExistingRepoForBind = useCallback(
    (match: RepoNameMatchItem) => {
      actions.resetRepoForm()
      const found = data.repos.find(r => r.id === match.id)
      if (found) {
        actions.handleOpenControlDrawer(found, 'links')
        return
      }
      navigateModule(
        `/managed-repos/hub?group_id=${match.group_id}&repo_id=${match.id}&tab=links`,
      )
    },
    [actions, data.repos, navigateModule],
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

  const groupMenuItems: ActionDropdownItem[] =
    isAdmin && data.selectedGroup
      ? !data.selectedGroup.parent_id
        ? [
            {
              key: 'delete-root-group',
              label: '移除根组',
              icon: <Trash2 size={13} />,
              tone: 'danger',
              title: '从系统移除根组及其辖下所有同步数据',
              onClick: () => actions.handleDeleteGroup(data.selectedGroup!),
            },
          ]
        : [
            {
              key: 'toggle-hide-group',
              label: data.selectedGroup.is_hidden ? '显示此组' : '隐藏此组',
              icon: data.selectedGroup.is_hidden ? <Eye size={13} /> : <EyeOff size={13} />,
              title: data.selectedGroup.is_hidden
                ? '取消屏蔽隐藏，使此组重新在大盘和树节点中展示'
                : '将该组屏蔽隐藏，默认不参与展示',
              onClick: () => actions.handleToggleGroupHide(data.selectedGroup!),
            },
          ]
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
        {/* 当前组信息与快捷操作（紧凑单行） */}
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
          </div>

          <div className="flex-center gap-sm code-mrepo-header-actions">
            {isAdmin && data.selectedGroup && (
              <>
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
                <ActionDropdownMenu
                  items={groupMenuItems}
                  ariaLabel="当前分组更多操作"
                  triggerTitle="分组更多操作"
                />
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
            hasActiveFilters={hasActiveFilters}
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
            onResetFilters={handleResetFilters}
            onBatchOffboard={() => actions.handleOffboardRepos(actions.selectedRepoIds)}
            onOpenBatchEdit={actions.openBatchEditDrawer}
            onClearSelection={() => actions.setSelectedRepoIds([])}
          />

          <RepoTable
            isAdmin={isAdmin}
            currentUserId={data.currentUser?.id}
            isEmbedded={isEmbedded}
            paginatedRepos={data.paginatedRepos}
            totalItems={data.totalItems}
            hasActiveFilters={hasActiveFilters}
            hasAnyGroups={data.groups.length > 0}
            linkageMap={data.linkageMap}
            complianceMap={data.complianceMap}
            exemptRepoTags={data.exemptRepoTags}
            selectedRepoIds={actions.selectedRepoIds}
            busyActionRepoId={actions.busyActionRepoId}
            auditingRepoId={actions.auditingRepoId}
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
        auditingRepoId={actions.auditingRepoId}
        isCleaningBranches={actions.isCleaningBranches}
        repoMembers={actions.repoMembers}
        isLoadingRepoMembers={actions.isLoadingRepoMembers}
        repoMembersError={actions.repoMembersError}
        linkageMap={data.linkageMap}
        isAdmin={isAdmin}
        currentUserId={data.currentUser?.id}
        isEmbedded={isEmbedded}
        complianceReport={actions.complianceReport}
        complianceHistory={actions.complianceHistory}
        remediationLogs={actions.remediationLogs}
        complianceExemptions={actions.complianceExemptions}
        isLoadingCompliance={actions.isLoadingCompliance}
        isAuditingCompliance={actions.isAuditingCompliance}
        rollingBackLogId={actions.rollingBackLogId}
        oauthStatus={actions.oauthStatus}
        isRevokingIdentity={actions.isRevokingOAuth}
        busyActionRepoId={actions.busyActionRepoId}
        archTree={data.archTree}
        exemptRepoTags={data.exemptRepoTags}
        systemUsers={data.systemUsers}
        systemDepartments={data.systemDepartments}
        systemProducts={data.systemProducts}
        systemSubsystems={data.systemSubsystems}
        editProductID={actions.editProductID}
        editForm={actions.editForm}
        editMemberQuery={actions.editMemberQuery}
        isSavingEdit={actions.isSavingEdit}
        bindArchMode={actions.bindArchMode}
        bindArchBindings={actions.bindArchBindings}
        bindExemptTags={actions.bindExemptTags}
        bindExemptReason={actions.bindExemptReason}
        bindExemptSyncToBench={actions.bindExemptSyncToBench}
        bindOwnerId={actions.bindOwnerId}
        bindDepartmentId={actions.bindDepartmentId}
        bindReason={actions.bindReason}
        isSubmittingArchBind={actions.isSubmittingArchBind}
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
        onAuthorizeIdentity={actions.handleAuthorizeCodeHubOAuth}
        onRevokeIdentity={actions.handleRevokeCodeHubOAuth}
        onCreateComplianceExemption={actions.handleCreateComplianceExemption}
        onRenewComplianceExemption={actions.handleRenewComplianceExemption}
        onRevokeComplianceExemption={actions.handleRevokeComplianceExemption}
        onNotifyOwner={actions.handleNotifyOwner}
        onRefreshRepoMembers={() => {
          if (actions.activeRepo) {
            void actions.fetchRepoMembers(actions.activeRepo.id, true)
          }
        }}
        onNavigateBenchRepo={handleNavigateBenchRepo}
        onNavigateArchTree={handleNavigateArchTree}
        onNavigateApprovals={handleNavigateApprovals}
        onOpenEditDrawer={actions.openEditDrawer}
        onToggleArchive={actions.handleToggleRepoArchive}
        onRetrySync={actions.handleRetrySync}
        onOffboardRepo={(repoId) => actions.handleOffboardRepos([repoId])}
        onRefreshArchTree={data.fetchArchTree}
        onEditProductIDChange={actions.setEditProductID}
        onEditFormChange={actions.setEditForm}
        onEditMemberQueryChange={actions.setEditMemberQuery}
        onResetEditForm={actions.handleResetEditForm}
        onSubmitEditRepo={actions.handleSaveEditRepo}
        onBindArchModeChange={actions.setBindArchMode}
        onBindArchBindingsChange={actions.setBindArchBindings}
        onBindExemptTagsChange={actions.setBindExemptTags}
        onBindExemptReasonChange={actions.setBindExemptReason}
        onBindExemptSyncToBenchChange={actions.setBindExemptSyncToBench}
        onBindOwnerIdChange={actions.setBindOwnerId}
        onBindDepartmentIdChange={actions.setBindDepartmentId}
        onBindReasonChange={actions.setBindReason}
        onSubmitArchBindApproval={actions.handleSubmitArchBindApproval}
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
        apiBase={apiBase}
        token={token}
        groups={data.groups}
        systemUsers={data.systemUsers}
        systemDepartments={data.systemDepartments}
        archTree={data.archTree}
        exemptRepoTags={data.exemptRepoTags}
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
        archBindMode={actions.newRepoArchBindMode}
        exemptReason={actions.newRepoExemptReason}
        exemptSyncToBench={actions.newRepoExemptSyncToBench}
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
        onArchBindModeChange={actions.setNewRepoArchBindMode}
        onExemptReasonChange={actions.setNewRepoExemptReason}
        onExemptSyncToBenchChange={actions.setNewRepoExemptSyncToBench}
        onArchBindingsChange={actions.setNewRepoArchBindings}
        onRefreshArchTree={data.fetchArchTree}
        onOpenExistingRepoForBind={handleOpenExistingRepoForBind}
        onNavigateApprovals={() => {
          actions.resetRepoForm()
          handleNavigateApprovals()
        }}
      />

      {/* R2 发起归档审批弹窗 */}
      <Modal
        open={actions.archiveRequestTarget !== null}
        onClose={() => actions.setArchiveRequestTarget(null)}
        title={`发起归档审批${actions.archiveRequestTarget ? ` — ${actions.archiveRequestTarget.name}` : ''}`}
        footer={null}
      >
        <form onSubmit={actions.handleSubmitArchiveApprovalRequest} className="code-mrepo-form">
          <div className="code-mrepo-alert-banner">
            <div>
              归档须走 R2 审批流：核准后平台自动执行软归档并停用 CodeBench 关联；若开启远端归档联动则会同步归档 CodeHub 仓库。
            </div>
          </div>
          <div className="code-mrepo-field-group">
            <label className="code-mrepo-label">归档申请理由 *</label>
            <textarea
              rows={3}
              required
              value={actions.archiveReason}
              onChange={(e) => actions.setArchiveReason(e.target.value)}
              className="code-mrepo-textarea"
              placeholder="请说明代码仓长期静默、业务下线或合并迁移背景..."
            />
          </div>
          <div className="code-mrepo-field-group">
            <label className="code-mrepo-label">Owner 确认模式</label>
            <select
              value={actions.archiveConfirmMode}
              onChange={(e) =>
                actions.setArchiveConfirmMode(
                  e.target.value === 'timeout_30d' ? 'timeout_30d' : 'owner_confirmed',
                )
              }
              className="code-mrepo-input"
            >
              <option value="owner_confirmed">已获仓库 Owner 确认</option>
              <option value="timeout_30d">静默公告满 30 天无异议兜底</option>
            </select>
          </div>
          <div className="code-mrepo-field-group">
            <label className="code-mrepo-label">确认备注（选填）</label>
            <input
              type="text"
              value={actions.archiveConfirmNote}
              onChange={(e) => actions.setArchiveConfirmNote(e.target.value)}
              className="code-mrepo-input"
              placeholder="例如：与负责人沟通确认下线"
            />
          </div>
          <div className="code-mrepo-form-actions">
            <button
              type="button"
              onClick={() => actions.setArchiveRequestTarget(null)}
              className="btn btn-secondary"
            >
              取消
            </button>
            <button
              type="submit"
              className="btn btn-danger"
              disabled={actions.isSubmittingArchiveRequest}
            >
              {actions.isSubmittingArchiveRequest ? '提交中...' : '提交归档审批'}
            </button>
          </div>
        </form>
      </Modal>

      {/* R2 管理员恢复归档弹窗 */}
      <Modal
        open={actions.restoreTarget !== null}
        onClose={() => actions.setRestoreTarget(null)}
        title={`恢复已归档代码仓${actions.restoreTarget ? ` — ${actions.restoreTarget.name}` : ''}`}
        footer={null}
      >
        <form onSubmit={actions.handleSubmitRestoreRepo} className="code-mrepo-form">
          <div className="code-mrepo-field-group">
            <label className="code-mrepo-label">恢复归档原因 *</label>
            <textarea
              rows={3}
              required
              value={actions.restoreReason}
              onChange={(e) => actions.setRestoreReason(e.target.value)}
              className="code-mrepo-textarea"
              placeholder="请填写恢复仓库活跃管控的业务依据（记入审计日志）"
            />
          </div>
          <div className="code-mrepo-form-actions">
            <button
              type="button"
              onClick={() => actions.setRestoreTarget(null)}
              className="btn btn-secondary"
            >
              取消
            </button>
            <button
              type="submit"
              className="btn btn-primary"
              disabled={actions.isRestoringRepo}
            >
              {actions.isRestoringRepo ? '恢复中...' : '确认恢复'}
            </button>
          </div>
        </form>
      </Modal>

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
        onClose={actions.handleCloseRemediationModal}
        onRefreshPlan={actions.handleOpenRemediationModal}
        onApply={actions.handleApplyRemediation}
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
