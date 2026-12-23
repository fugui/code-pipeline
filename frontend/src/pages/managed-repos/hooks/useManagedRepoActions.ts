import { useState, useEffect, useCallback, useRef } from 'react'
import type React from 'react'
import { useConfirm } from '@code/common'
import {
  buildArchBindApprovalPayload,
  buildRepoCreateApprovalPayload,
  type RepoCreateDraft,
} from '../../../utils/approvalHelpers'
import {
  buildOAuthReturnToPath,
  isRepoCoveredByOAuthGrant,
  resolveManagedRepoResourcePath,
} from '../../../utils/complianceHelpers'
import {
  CODEHUB_OAUTH_CHANNEL,
  CODEHUB_OAUTH_POPUP_NAME,
  buildOAuthPopupFeatures,
  parseCodeHubOAuthPopupMessage,
} from '../../../utils/codehubOAuthPopup'
import { STANDARD_EXEMPT_TAGS } from '../../../utils/governanceHelpers'
import type {
  ApplyRemediationRequest,
  ApprovalArchBindingItem,
  ArchTreeNodeOption,
  ComplianceExemption,
  ComplianceRemediationLog,
  CodeHubOAuthStatus,
  RemediationExecutionResponse,
  RemediationPlan,
  RepoComplianceReport,
} from '../../../types'
import {
  buildBatchEditPayload,
  buildEditRepoPayload,
  isBenchRepoManaged,
  type BatchEditManagedRepoForm,
  type EditManagedRepoForm,
  type ManagedDrawerTab,
  type ManagedRepoLinkageItem,
} from '../../../utils/managedRepoLinkage'
import {
  applyRepoRemediation,
  batchUpdateManagedRepos,
  cleanupManagedRepoBranches,
  createManagedApproval,
  createManagedGroup,
  createManagedRepoBranch,
  createRepoComplianceExemption,
  deleteCodeHubOAuth,
  deleteManagedGroup,
  deleteRepoComplianceExemption,
  getCodeHubOAuthAuthorizeUrl,
  getCodeHubOAuthStatus,
  getErrorMessage,
  getManagedRepoBranchesAudit,
  getManagedRepoMembers,
  getRepoComplianceHistory,
  getRepoComplianceReport,
  getRepoRemediationLogs,
  listRepoComplianceExemptions,
  notifyManagedRepoBranchOwner,
  offboardManagedReposFromBench,
  planRepoRemediation,
  renewRepoComplianceExemption,
  restoreManagedRepo,
  retryManagedRepoSync,
  rollbackRepoRemediation,
  syncManagedGroup,
  toggleManagedGroupHide,
  triggerManagedRepoBranchAudit,
  triggerSingleRepoComplianceAudit,
  updateManagedRepo,
} from '../../../api'
import type {
  BranchMonitor,
  ManagedGroup,
  ManagedRepoMember,
  ManagedRepoMembersResponse,
  ManagedRepository,
  SystemProductOption,
  SystemSubsystemOption,
  SystemUserOption,
} from '../types'

export interface UseManagedRepoActionsParams {
  apiBase: string
  token: string
  groups: ManagedGroup[]
  setGroups: React.Dispatch<React.SetStateAction<ManagedGroup[]>>
  repos: ManagedRepository[]
  selectedGroup: ManagedGroup | null
  setSelectedGroup: React.Dispatch<React.SetStateAction<ManagedGroup | null>>
  linkageMap: Record<string, ManagedRepoLinkageItem>
  systemUsers: SystemUserOption[]
  systemProducts: SystemProductOption[]
  systemSubsystems: SystemSubsystemOption[]
  exemptRepoTags?: string[]
  fetchGroups: () => void
  fetchRepos: (groupId?: number, includeArchivedOverride?: boolean) => void
  fetchLinkageSummary: () => void
  archTree: ArchTreeNodeOption[]
  fetchArchTree: () => void
  clearDeepLinkParams: () => void
  onComplianceReportUpdated?: (report: RepoComplianceReport) => void
  showToast: (type: 'success' | 'error' | 'warning', text: string) => void
}

const INITIAL_EDIT_FORM: EditManagedRepoForm = {
  owner_id: '',
  department_id: '',
  subsystem_id: '',
  default_branch: 'master',
  language: 'C',
  machine_types: [],
  tags: '',
  related_members: [],
  description: '',
}

const INITIAL_BATCH_EDIT_FORM: BatchEditManagedRepoForm = {
  enabled: {
    owner_id: false,
    department_id: false,
    subsystem_id: false,
    default_branch: false,
    language: false,
    machine_type: false,
  },
  owner_id: '',
  department_id: '',
  subsystem_id: '',
  default_branch: 'master',
  language: 'C',
  machine_types: ['SCH'],
}

export function useManagedRepoActions({
  apiBase,
  token,
  groups,
  setGroups,
  repos,
  selectedGroup,
  setSelectedGroup,
  linkageMap,
  systemUsers,
  systemProducts,
  systemSubsystems,
  exemptRepoTags = [...STANDARD_EXEMPT_TAGS],
  fetchGroups,
  fetchRepos,
  fetchLinkageSummary,
  archTree,
  fetchArchTree,
  clearDeepLinkParams,
  onComplianceReportUpdated,
  showToast,
}: UseManagedRepoActionsParams) {
  const confirmDialog = useConfirm()

  // 管控抽屉状态
  const [activeRepo, setActiveRepo] = useState<ManagedRepository | null>(null)
  const [branches, setBranches] = useState<BranchMonitor[]>([])
  const [branchStatusFilter, setBranchStatusFilter] = useState<string>('all')
  const [auditingRepoId, setAuditingRepoId] = useState<number | null>(null)
  const [selectedBranchNames, setSelectedBranchNames] = useState<string[]>([])
  const [isCleaningBranches, setIsCleaningBranches] = useState(false)
  const [activeTab, setActiveTab] = useState<ManagedDrawerTab>('branches')
  const [complianceReport, setComplianceReport] = useState<RepoComplianceReport | null>(null)
  const [complianceHistory, setComplianceHistory] = useState<RepoComplianceReport[]>([])
  const [remediationLogs, setRemediationLogs] = useState<ComplianceRemediationLog[]>([])
  const [complianceExemptions, setComplianceExemptions] = useState<ComplianceExemption[]>([])
  const [isLoadingCompliance, setIsLoadingCompliance] = useState(false)
  const [isAuditingCompliance, setIsAuditingCompliance] = useState(false)
  const [remediationModalOpen, setRemediationModalOpen] = useState(false)
  const [remediationPlan, setRemediationPlan] = useState<RemediationPlan | null>(null)
  const [remediationResult, setRemediationResult] = useState<RemediationExecutionResponse | null>(null)
  const [isLoadingRemediationPlan, setIsLoadingRemediationPlan] = useState(false)
  const [isApplyingRemediation, setIsApplyingRemediation] = useState(false)
  // CodeHub OAuth 用户身份授权状态（侧边抽屉顶部展示；合规诊断/一键合格/分支与成员操作优先使用本人身份）
  const [oauthStatus, setOauthStatus] = useState<CodeHubOAuthStatus | null>(null)
  const [isRevokingOAuth, setIsRevokingOAuth] = useState(false)
  const oauthPopupRef = useRef<Window | null>(null)
  const oauthPopupCleanupRef = useRef<(() => void) | null>(null)
  const activeTabRef = useRef<ManagedDrawerTab>(activeTab)
  const oauthStatusRef = useRef<CodeHubOAuthStatus | null>(oauthStatus)
  const repoMembersErrorRef = useRef<string>('')
  activeTabRef.current = activeTab
  oauthStatusRef.current = oauthStatus
  const [rollingBackLogId, setRollingBackLogId] = useState<number | null>(null)

  // 批量选择与操作忙碌态
  const [selectedRepoIds, setSelectedRepoIds] = useState<number[]>([])
  const [busyActionRepoId, setBusyActionRepoId] = useState<number | null>(null)
  const [isBatchProcessing, setIsBatchProcessing] = useState(false)
  const [isSyncingGroup, setIsSyncingGroup] = useState(false)

  // 单个编辑元数据表单状态（已合并入单仓管控抽屉「基本信息」Tab）
  const [editProductID, setEditProductID] = useState<number | ''>('')
  const [editForm, setEditForm] = useState<EditManagedRepoForm>(INITIAL_EDIT_FORM)
  const [editMemberQuery, setEditMemberQuery] = useState('')
  const [isSavingEdit, setIsSavingEdit] = useState(false)

  // 批量编辑元数据抽屉状态
  const [showBatchEditDrawer, setShowBatchEditDrawer] = useState(false)
  const [batchProductID, setBatchProductID] = useState<number | ''>('')
  const [batchEditForm, setBatchEditForm] = useState<BatchEditManagedRepoForm>(INITIAL_BATCH_EDIT_FORM)
  const [isSavingBatchEdit, setIsSavingBatchEdit] = useState(false)

  // 存量仓架构绑定 / 豁免申请表单状态
  const [bindArchMode, setBindArchMode] = useState<'existing' | 'exempt'>('existing')
  const [bindArchBindings, setBindArchBindings] = useState<ApprovalArchBindingItem[]>([])
  const [bindExemptTags, setBindExemptTags] = useState('')
  const [bindExemptReason, setBindExemptReason] = useState('')
  const [bindExemptSyncToBench, setBindExemptSyncToBench] = useState(true)
  const [bindOwnerId, setBindOwnerId] = useState<number | ''>('')
  const [bindDepartmentId, setBindDepartmentId] = useState<number | ''>('')
  const [bindReason, setBindReason] = useState('')
  const [isSubmittingArchBind, setIsSubmittingArchBind] = useState(false)

  // 远端成员与权限只读视图状态（懒加载 + 竞态保护）
  const [repoMembers, setRepoMembers] = useState<ManagedRepoMembersResponse | null>(null)
  const [isLoadingRepoMembers, setIsLoadingRepoMembers] = useState(false)
  const [repoMembersError, setRepoMembersError] = useState('')
  repoMembersErrorRef.current = repoMembersError
  const membersRequestRepoIdRef = useRef<number | null>(null)

  // 未合并分支强二次确认弹窗状态
  const [unmergedCleanupModalBranches, setUnmergedCleanupModalBranches] = useState<string[] | null>(null)
  const [unmergedCleanupConfirmInput, setUnmergedCleanupConfirmInput] = useState('')

  // 弹窗可见性
  const [showGroupModal, setShowGroupModal] = useState(false)
  const [showRepoModal, setShowRepoModal] = useState(false)
  const [showBranchModal, setShowBranchModal] = useState(false)

  // 引入根组表单
  const [newGroupName, setNewGroupName] = useState('')
  const [newGroupPath, setNewGroupPath] = useState('')

  // 申请新建代码仓表单
  const [newRepoName, setNewRepoName] = useState('')
  const [newRepoGroup, setNewRepoGroup] = useState<number>(0)
  const [newRepoOwnerID, setNewRepoOwnerID] = useState<number | ''>('')
  const [ownerSearchQuery, setOwnerSearchQuery] = useState('')
  const [showOwnerDropdown, setShowOwnerDropdown] = useState(false)
  const [newRepoSubsystemID, setNewRepoSubsystemID] = useState<number | ''>('')
  const [newRepoProductID, setNewRepoProductID] = useState<number | ''>('')
  const [newRepoDepartmentID, setNewRepoDepartmentID] = useState<number | ''>('')
  const [newRepoLanguage, setNewRepoLanguage] = useState('C')
  const [newRepoMachineTypes, setNewRepoMachineTypes] = useState<string[]>(['SCH'])
  const [newRepoTags, setNewRepoTags] = useState('')
  const [newRepoDescription, setNewRepoDescription] = useState('')
  const [newRepoDefaultBranch, setNewRepoDefaultBranch] = useState('master')
  const [newRepoArchBindMode, setNewRepoArchBindMode] = useState<'existing' | 'exempt'>('existing')
  const [newRepoExemptReason, setNewRepoExemptReason] = useState('')
  const [newRepoExemptSyncToBench, setNewRepoExemptSyncToBench] = useState(true)
  const [newRepoArchBindings, setNewRepoArchBindings] = useState<ApprovalArchBindingItem[]>([])
  const [isSubmittingCreateRepo, setIsSubmittingCreateRepo] = useState(false)

  // R2 发起归档审批 / 管理员恢复归档弹窗状态
  const [archiveRequestTarget, setArchiveRequestTarget] = useState<ManagedRepository | null>(null)
  const [archiveReason, setArchiveReason] = useState('')
  const [archiveConfirmMode, setArchiveConfirmMode] = useState<'owner_confirmed' | 'timeout_30d'>('owner_confirmed')
  const [archiveConfirmNote, setArchiveConfirmNote] = useState('')
  const [isSubmittingArchiveRequest, setIsSubmittingArchiveRequest] = useState(false)

  const [restoreTarget, setRestoreTarget] = useState<ManagedRepository | null>(null)
  const [restoreReason, setRestoreReason] = useState('')
  const [isRestoringRepo, setIsRestoringRepo] = useState(false)

  // 新建分支表单
  const [newBranchName, setNewBranchName] = useState('')
  const [newBranchSource, setNewBranchSource] = useState('master')
  const [branchNameError, setBranchNameError] = useState('')
  const [isCreatingBranch, setIsCreatingBranch] = useState(false)

  // 仅存在单一产品时自动预设
  useEffect(() => {
    if (systemProducts.length === 1) {
      setNewRepoProductID(prev => (prev === '' ? systemProducts[0].id : prev))
    }
  }, [systemProducts])

  // 当选择“责任人”后，若“所属部门”当前没有值，默认填上责任人所在的部门
  useEffect(() => {
    if (newRepoOwnerID !== '' && newRepoOwnerID !== 0) {
      const ownerObj = systemUsers.find(u => u.id === Number(newRepoOwnerID))
      if (ownerObj && ownerObj.department_id) {
        setNewRepoDepartmentID(prev => (!prev || prev === 0 ? ownerObj.department_id || '' : prev))
      }
    }
  }, [newRepoOwnerID, systemUsers])

  // 同步打开中的管控抽屉实体，确保修订或重试后抽屉内元数据实时刷新
  useEffect(() => {
    if (!activeRepo) return
    const updated = repos.find(r => r.id === activeRepo.id)
    if (updated && updated !== activeRepo) {
      setActiveRepo(updated)
    }
  }, [repos, activeRepo])

  useEffect(() => {
    if (activeTab === 'links' && activeRepo) {
      fetchArchTree()
    }
  }, [activeTab, activeRepo, fetchArchTree])

  const fetchBranchAudits = useCallback(
    (repoId: number, status = 'all') => {
      setSelectedBranchNames([])
      getManagedRepoBranchesAudit(repoId, status, { apiBase, token })
        .then(data => setBranches(Array.isArray(data) ? (data as unknown as BranchMonitor[]) : []))
        .catch(err => showToast('error', `获取分支审计列表失败: ${getErrorMessage(err)}`))
    },
    [apiBase, token, showToast],
  )

  const fetchRepoMembers = useCallback(
    async (repoId: number, force = false) => {
      if (!force && repoMembers?.repo_id === repoId) {
        return
      }
      membersRequestRepoIdRef.current = repoId
      setIsLoadingRepoMembers(true)
      setRepoMembersError('')
      try {
        const res = await getManagedRepoMembers(repoId, { apiBase, token })
        if (membersRequestRepoIdRef.current !== repoId) {
          return
        }
        setRepoMembers({
          ...res,
          items: Array.isArray(res.items) ? (res.items as ManagedRepoMember[]) : [],
        })
      } catch (err) {
        if (membersRequestRepoIdRef.current !== repoId) {
          return
        }
        setRepoMembersError(getErrorMessage(err, '获取远端仓库成员失败'))
      } finally {
        if (membersRequestRepoIdRef.current === repoId) {
          setIsLoadingRepoMembers(false)
        }
      }
    },
    [apiBase, token, repoMembers?.repo_id],
  )

  const fetchRepoComplianceData = useCallback(
    async (repoId: number) => {
      setIsLoadingCompliance(true)
      try {
        const [repResult, histResult, logsResult, exResult] = await Promise.allSettled([
          getRepoComplianceReport(repoId, { apiBase, token }),
          getRepoComplianceHistory(repoId, 90, { apiBase, token }),
          getRepoRemediationLogs(repoId, 30, { apiBase, token }),
          listRepoComplianceExemptions(repoId, { apiBase, token }),
        ])
        if (repResult.status === 'fulfilled') {
          setComplianceReport(repResult.value)
        } else {
          setComplianceReport(null)
        }
        if (histResult.status === 'fulfilled') {
          setComplianceHistory(Array.isArray(histResult.value) ? histResult.value : [])
        } else {
          setComplianceHistory([])
        }
        if (logsResult.status === 'fulfilled') {
          setRemediationLogs(Array.isArray(logsResult.value) ? logsResult.value : [])
        } else {
          setRemediationLogs([])
        }
        if (exResult.status === 'fulfilled') {
          setComplianceExemptions(Array.isArray(exResult.value) ? exResult.value : [])
        } else {
          setComplianceExemptions([])
        }
      } finally {
        setIsLoadingCompliance(false)
      }
    },
    [apiBase, token],
  )

  const initEditFormForRepo = useCallback(
    (repo: ManagedRepository) => {
      const subObj = systemSubsystems.find(s => s.id === repo.subsystem_id)
      const resolvedProdId = repo.subsystem?.parent_id ?? subObj?.parent_id ?? ''
      setEditProductID(resolvedProdId || '')
      setEditMemberQuery('')
      setEditForm({
        owner_id: repo.owner_id || '',
        department_id: repo.department_id ?? '',
        subsystem_id: repo.subsystem_id ?? '',
        default_branch: repo.default_branch || 'master',
        language: repo.language || 'C',
        machine_types: repo.machine_type
          ? repo.machine_type
              .split(',')
              .map(s => s.trim())
              .filter(Boolean)
          : [],
        tags: repo.tags || '',
        related_members: Array.isArray(repo.related_members) ? repo.related_members : [],
        description: repo.description || '',
      })
    },
    [systemSubsystems],
  )

  const activeRepoRef = useRef<ManagedRepository | null>(activeRepo)
  activeRepoRef.current = activeRepo
  const fetchOAuthStatus = useCallback(
    async (repoPathOverride?: string) => {
      try {
        const resource =
          repoPathOverride !== undefined
            ? repoPathOverride.trim()
            : resolveManagedRepoResourcePath(activeRepoRef.current)
        const st = await getCodeHubOAuthStatus({
          apiBase,
          token,
          resource: resource || undefined,
        })
        setOauthStatus(st)
      } catch {
        // 状态获取失败不阻断修复流程，仅不展示身份提示
        setOauthStatus(null)
      }
    },
    [apiBase, token],
  )

  const handleOpenControlDrawer = useCallback(
    (repo: ManagedRepository, targetTab: ManagedDrawerTab = 'links') => {
      setActiveRepo(repo)
      initEditFormForRepo(repo)
      setBindArchMode('existing')
      setBindArchBindings([])
      setBindExemptTags('')
      setBindExemptReason('')
      setBindExemptSyncToBench(true)
      setBindOwnerId('')
      setBindDepartmentId('')
      setBindReason('')
      setComplianceReport(null)
      setComplianceHistory([])
      setRemediationLogs([])
      setComplianceExemptions([])
      membersRequestRepoIdRef.current = null
      setRepoMembers(null)
      setRepoMembersError('')
      setIsLoadingRepoMembers(false)
      fetchBranchAudits(repo.id)
      void fetchOAuthStatus(resolveManagedRepoResourcePath(repo))
      setActiveTab(targetTab)
      if (targetTab === 'links') {
        fetchArchTree()
      }
      if (targetTab === 'compliance') {
        void fetchRepoComplianceData(repo.id)
      }
      if (targetTab === 'acl') {
        void fetchRepoMembers(repo.id, true)
      }
    },
    [initEditFormForRepo, fetchBranchAudits, fetchOAuthStatus, fetchArchTree, fetchRepoComplianceData, fetchRepoMembers],
  )

  const handleDrawerTabChange = useCallback(
    (tab: ManagedDrawerTab) => {
      setActiveTab(tab)
      if (!activeRepo) return
      if (tab === 'links') {
        fetchArchTree()
      } else if (tab === 'settings') {
        initEditFormForRepo(activeRepo)
      } else if (tab === 'compliance' && !complianceReport && !isLoadingCompliance) {
        void fetchRepoComplianceData(activeRepo.id)
      } else if (tab === 'acl' && repoMembers?.repo_id !== activeRepo.id && !isLoadingRepoMembers) {
        void fetchRepoMembers(activeRepo.id)
      }
    },
    [
      activeRepo,
      complianceReport,
      isLoadingCompliance,
      repoMembers?.repo_id,
      isLoadingRepoMembers,
      fetchArchTree,
      initEditFormForRepo,
      fetchRepoComplianceData,
      fetchRepoMembers,
    ],
  )

  const handleTriggerComplianceAudit = useCallback(
    async (repoId: number) => {
      setIsAuditingCompliance(true)
      try {
        const report = await triggerSingleRepoComplianceAudit(repoId, { apiBase, token })
        setComplianceReport(report)
        onComplianceReportUpdated?.(report)
        showToast('success', `合规复检完成：${report.grade} 级 (${report.score} 分)`)
        try {
          const hist = await getRepoComplianceHistory(repoId, 90, { apiBase, token })
          setComplianceHistory(Array.isArray(hist) ? hist : [])
        } catch {
          // 历史趋势刷新失败不阻断复检结果展示
        }
      } catch (err) {
        showToast('error', `合规复检失败: ${getErrorMessage(err, '合规复检请求失败')}`)
      } finally {
        setIsAuditingCompliance(false)
      }
    },
    [apiBase, token, onComplianceReportUpdated, showToast],
  )

  // 组件卸载时清理未关闭的 OAuth 弹窗监听与轮询定时器
  useEffect(() => {
    return () => {
      oauthPopupCleanupRef.current?.()
      oauthPopupCleanupRef.current = null
    }
  }, [])

  const handleAuthorizeCodeHubOAuth = useCallback(
    async (repoPathOverride?: string) => {
      const currTab = activeTabRef.current
      const returnTab: ManagedDrawerTab =
        currTab === 'compliance' || currTab === 'branches' || currTab === 'acl'
          ? currTab
          : 'compliance'
      const returnTo = buildOAuthReturnToPath(
        window.location.pathname,
        window.location.search,
        activeRepo?.id,
        returnTab,
      )
      const targetRepoPath =
        (repoPathOverride || '').trim() ||
        resolveManagedRepoResourcePath(activeRepo, remediationPlan?.repo_path)
      const resources = targetRepoPath ? [targetRepoPath] : undefined

      // 在异步请求之前同步打开占位窗口，避免被浏览器拦截为非用户手势弹窗
      const popup = window.open(
        'about:blank',
        CODEHUB_OAUTH_POPUP_NAME,
        buildOAuthPopupFeatures(window),
      )

      // 若被浏览器拦截，自动降级为原当前窗口跳转模式
      if (!popup) {
        try {
          const res = await getCodeHubOAuthAuthorizeUrl({
            apiBase,
            token,
            returnTo,
            resources,
          })
          if (!res?.authorize_url) {
            showToast('error', '未获取到有效的 CodeHub 授权地址')
            return
          }
          window.location.href = res.authorize_url
        } catch (err) {
          showToast('error', `发起 CodeHub 授权失败: ${getErrorMessage(err, '请求失败')}`)
        }
        return
      }

      oauthPopupCleanupRef.current?.()
      oauthPopupRef.current = popup
      try {
        popup.document.title = 'CodeHub 身份授权'
        popup.document.body.innerText = '正在前往 CodeHub 授权页面...'
      } catch {
        // 跨域或受限环境下忽略占位文本写入错误
      }

      let finished = false
      let channel: BroadcastChannel | null = null
      let pollTimer: number | null = null
      let timeoutTimer: number | null = null

      const cleanup = () => {
        window.removeEventListener('message', handleWindowMessage)
        if (channel) {
          try {
            channel.close()
          } catch {
            // 忽略关闭异常
          }
          channel = null
        }
        if (pollTimer !== null) {
          window.clearInterval(pollTimer)
          pollTimer = null
        }
        if (timeoutTimer !== null) {
          window.clearTimeout(timeoutTimer)
          timeoutTimer = null
        }
        if (oauthPopupCleanupRef.current === cleanup) {
          oauthPopupCleanupRef.current = null
        }
        if (oauthPopupRef.current === popup) {
          oauthPopupRef.current = null
        }
      }

      const finish = (status?: 'success' | 'error') => {
        if (finished) return
        finished = true
        cleanup()
        void fetchOAuthStatus(targetRepoPath)
        if (status === 'success') {
          showToast('success', 'CodeHub 本人身份授权成功，后续该仓诊断、修复与分支/成员操作将优先使用本人账号执行')
          if (activeTabRef.current === 'acl' && activeRepo && repoMembersErrorRef.current) {
            void fetchRepoMembers(activeRepo.id, true)
          }
        } else if (status === 'error') {
          showToast('error', 'CodeHub 身份授权未完成或已失败，请重试')
        }
      }

      const handleWindowMessage = (event: MessageEvent) => {
        if (event.origin !== window.location.origin) return
        const msg = parseCodeHubOAuthPopupMessage(event.data)
        if (!msg) return
        finish(msg.status)
      }

      try {
        const res = await getCodeHubOAuthAuthorizeUrl({
          apiBase,
          token,
          returnTo,
          resources,
          mode: 'popup',
        })
        if (!res?.authorize_url) {
          if (!popup.closed) popup.close()
          showToast('error', '未获取到有效的 CodeHub 授权地址')
          return
        }

        oauthPopupCleanupRef.current = cleanup
        window.addEventListener('message', handleWindowMessage)

        if (typeof BroadcastChannel !== 'undefined') {
          try {
            channel = new BroadcastChannel(CODEHUB_OAUTH_CHANNEL)
            channel.onmessage = (event: MessageEvent) => {
              const msg = parseCodeHubOAuthPopupMessage(event.data)
              if (!msg) return
              finish(msg.status)
            }
          } catch {
            channel = null
          }
        }

        pollTimer = window.setInterval(() => {
          if (popup.closed) {
            finish()
          }
        }, 500)
        timeoutTimer = window.setTimeout(() => {
          finish()
        }, 10 * 60 * 1000)

        popup.location.href = res.authorize_url
        popup.focus()
      } catch (err) {
        cleanup()
        if (!popup.closed) popup.close()
        showToast('error', `发起 CodeHub 授权失败: ${getErrorMessage(err, '请求失败')}`)
      }
    },
    [apiBase, token, activeRepo, remediationPlan?.repo_path, fetchOAuthStatus, fetchRepoMembers, showToast],
  )

  const handleRevokeCodeHubOAuth = useCallback(
    async (repoPath?: string) => {
      const target = (repoPath || '').trim()
      setIsRevokingOAuth(true)
      try {
        await deleteCodeHubOAuth({ apiBase, token, resource: target || undefined })
        await fetchOAuthStatus(resolveManagedRepoResourcePath(activeRepoRef.current))
        showToast(
          'success',
          target
            ? '已解除当前仓库 CodeHub 授权（不影响其他已授权仓库）'
            : '已解除 CodeHub 授权，后续远端操作将回落至平台服务账号执行',
        )
      } catch (err) {
        showToast('error', `解除授权失败: ${getErrorMessage(err, '请求失败')}`)
      } finally {
        setIsRevokingOAuth(false)
      }
    },
    [apiBase, token, fetchOAuthStatus, showToast],
  )

  const handleOpenRemediationModal = useCallback(
    async (repoId: number) => {
      setRemediationModalOpen(true)
      setRemediationPlan(null)
      setRemediationResult(null)
      setIsLoadingRemediationPlan(true)
      void fetchOAuthStatus()
      try {
        const plan = await planRepoRemediation(repoId, { apiBase, token })
        setRemediationPlan(plan)
      } catch (err) {
        const errMsg = getErrorMessage(err, '预览请求失败')
        const st = oauthStatusRef.current
        const repoPath = resolveManagedRepoResourcePath(activeRepo)
        const covered =
          st?.authorized === true &&
          isRepoCoveredByOAuthGrant(st.granted_resources, repoPath, st.has_global_grant === true)
        const needAuthHint =
          st?.enabled === true && !covered && /401|403|权限|CH\.00401008/i.test(errMsg)
        showToast(
          'error',
          `获取一键合格修复方案失败: ${errMsg}${needAuthHint ? '。请先在侧边抽屉顶部点击「为当前仓库授权」后再试' : ''}`,
        )
        setRemediationModalOpen(false)
      } finally {
        setIsLoadingRemediationPlan(false)
      }
    },
    [apiBase, token, activeRepo, showToast, fetchOAuthStatus],
  )

  const handleCloseRemediationModal = useCallback(() => {
    setRemediationModalOpen(false)
    setRemediationPlan(null)
    setRemediationResult(null)
  }, [])

  const handleApplyRemediation = useCallback(
    async (repoId: number, payload: ApplyRemediationRequest) => {
      setIsApplyingRemediation(true)
      try {
        const res = await applyRepoRemediation(repoId, payload, { apiBase, token })
        setRemediationResult(res)
        if (res.report) {
          setComplianceReport(res.report)
          onComplianceReportUpdated?.(res.report)
        }
        const execLog = res.remediation_log || res.log
        if (execLog?.status === 'success') {
          showToast('success', '一键合格修复下发成功，已完成 Verify 自动复检！')
        } else {
          showToast('warning', `一键合格修复已执行（状态：${execLog?.status || 'partial_failed'}），请核对明细`)
        }
        try {
          const [hist, logs] = await Promise.all([
            getRepoComplianceHistory(repoId, 90, { apiBase, token }),
            getRepoRemediationLogs(repoId, 30, { apiBase, token }),
          ])
          setComplianceHistory(Array.isArray(hist) ? hist : [])
          setRemediationLogs(Array.isArray(logs) ? logs : [])
        } catch {
          // 刷新历史与流水失败不阻断当前执行结果展示
        }
      } catch (err) {
        showToast('error', `一键合格下发失败: ${getErrorMessage(err, '下发请求失败')}`)
      } finally {
        setIsApplyingRemediation(false)
      }
    },
    [apiBase, token, onComplianceReportUpdated, showToast],
  )

  const handleRollbackRemediation = useCallback(
    async (repoId: number, logEntry: ComplianceRemediationLog) => {
      const ok = await confirmDialog({
        title: `确认基于流水 #${logEntry.id} 的修改前快照回滚？`,
        content: `系统将仅对流水 #${logEntry.id} 本次修改过的 ${logEntry.selected_keys.length} 项配置执行精准恢复，并自动重新触发合规 Verify 复检，不会覆盖您后续手工调整的无关字段。`,
        type: 'danger',
        confirmText: '确认回滚',
      })
      if (!ok) return

      setRollingBackLogId(logEntry.id)
      try {
        const res = await rollbackRepoRemediation(repoId, logEntry.id, { apiBase, token })
        if (res.report) {
          setComplianceReport(res.report)
          onComplianceReportUpdated?.(res.report)
        }
        showToast('success', `已基于快照回滚流水 #${logEntry.id} 并完成复检`)
        try {
          const [hist, logs] = await Promise.all([
            getRepoComplianceHistory(repoId, 90, { apiBase, token }),
            getRepoRemediationLogs(repoId, 30, { apiBase, token }),
          ])
          setComplianceHistory(Array.isArray(hist) ? hist : [])
          setRemediationLogs(Array.isArray(logs) ? logs : [])
        } catch {
          // 忽略附属列表刷新错误
        }
      } catch (err) {
        showToast('error', `快照回滚失败: ${getErrorMessage(err, '回滚请求失败')}`)
      } finally {
        setRollingBackLogId(null)
      }
    },
    [confirmDialog, apiBase, token, onComplianceReportUpdated, showToast],
  )

  const handleCloseControlDrawer = useCallback(() => {
    setActiveRepo(null)
    setBindArchMode('existing')
    setBindArchBindings([])
    setBindExemptTags('')
    setBindExemptReason('')
    setBindExemptSyncToBench(true)
    setBindOwnerId('')
    setBindDepartmentId('')
    setBindReason('')
    membersRequestRepoIdRef.current = null
    setRepoMembers(null)
    setRepoMembersError('')
    setIsLoadingRepoMembers(false)
    setComplianceReport(null)
    setComplianceHistory([])
    setRemediationLogs([])
    clearDeepLinkParams()
  }, [clearDeepLinkParams])

  const handleTriggerAudit = useCallback(
    (repoId: number) => {
      setAuditingRepoId(repoId)
      triggerManagedRepoBranchAudit(repoId, { apiBase, token })
        .then(() => {
          showToast('success', '分支活跃度增量分析审计成功！')
          fetchBranchAudits(repoId, branchStatusFilter)
        })
        .catch(err => showToast('error', `启动审计失败: ${getErrorMessage(err, '审计分析请求失败')}`))
        .finally(() => setAuditingRepoId(prev => (prev === repoId ? null : prev)))
    },
    [apiBase, token, showToast, fetchBranchAudits, branchStatusFilter],
  )

  const handleNotifyOwner = useCallback(
    (repoId: number, branchName: string, author: string) => {
      notifyManagedRepoBranchOwner(
        repoId,
        { branch_name: branchName, owner_name: author },
        { apiBase, token },
      )
        .then(() => {
          showToast('success', `清理通知已成功送达负责人: ${author}`)
        })
        .catch(err => showToast('error', `发送通知失败: ${getErrorMessage(err, '发送通知失败')}`))
    },
    [apiBase, token, showToast],
  )

  const executeCleanupBranches = useCallback(
    (branchNames: string[]) => {
      if (!activeRepo || branchNames.length === 0) return
      setIsCleaningBranches(true)
      cleanupManagedRepoBranches(activeRepo.id, branchNames, { apiBase, token })
        .then(data => {
          showToast('success', data.message || '物理删除分支成功！')
          setSelectedBranchNames([])
          fetchBranchAudits(activeRepo.id, branchStatusFilter)
          fetchRepos(selectedGroup?.id)
        })
        .catch(err => showToast('error', `物理删除分支失败: ${getErrorMessage(err, '物理删除失败')}`))
        .finally(() => setIsCleaningBranches(false))
    },
    [activeRepo, apiBase, token, showToast, fetchBranchAudits, branchStatusFilter, fetchRepos, selectedGroup?.id],
  )

  const handleCleanupBranches = useCallback(
    async (branchNames: string[]) => {
      if (!activeRepo || branchNames.length === 0) return

      const targetBranches = branches.filter(b => branchNames.includes(b.branch_name))
      const hasUnmerged = targetBranches.some(b => b.status === 'unmerged_stale')

      if (hasUnmerged) {
        setUnmergedCleanupModalBranches(branchNames)
        setUnmergedCleanupConfirmInput('')
        return
      }

      const confirmMsg = `确定要在远程平台物理删除以下 ${branchNames.length} 个分支吗？\n\n${branchNames.slice(0, 8).join('\n')}${branchNames.length > 8 ? '\n...' : ''}\n\n注意：物理删除后无法撤销，但代码已安全合入主干。`
      const isConfirmed = await confirmDialog({
        title: '确认物理删除分支',
        content: confirmMsg,
        type: 'danger',
        confirmText: '确认删除',
      })
      if (!isConfirmed) return

      executeCleanupBranches(branchNames)
    },
    [activeRepo, branches, confirmDialog, executeCleanupBranches],
  )

  const handleConfirmUnmergedCleanup = useCallback(() => {
    if (!unmergedCleanupModalBranches) return
    if (unmergedCleanupConfirmInput !== 'DELETE') {
      showToast('error', '二次确认输入不匹配，已取消物理删除')
      return
    }
    const targetBranches = unmergedCleanupModalBranches
    setUnmergedCleanupModalBranches(null)
    setUnmergedCleanupConfirmInput('')
    executeCleanupBranches(targetBranches)
  }, [unmergedCleanupModalBranches, unmergedCleanupConfirmInput, showToast, executeCleanupBranches])

  const handleToggleRepoArchive = useCallback(
    (repo: ManagedRepository) => {
      if (repo.is_archived) {
        setRestoreTarget(repo)
        setRestoreReason('')
      } else {
        setArchiveRequestTarget(repo)
        setArchiveReason('')
        setArchiveConfirmMode('owner_confirmed')
        setArchiveConfirmNote('')
      }
    },
    [],
  )

  const handleSubmitArchiveApprovalRequest = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault()
      if (!archiveRequestTarget) return
      if (!archiveReason.trim()) {
        showToast('error', '请填写归档申请理由')
        return
      }
      setIsSubmittingArchiveRequest(true)
      try {
        await createManagedApproval(
          {
            type: 'archive',
            repo_id: archiveRequestTarget.id,
            reason: archiveReason.trim(),
            archive_owner_confirm_mode: archiveConfirmMode,
            archive_owner_confirm_note: archiveConfirmNote.trim(),
          },
          { apiBase, token },
        )
        showToast('success', `已为 ${archiveRequestTarget.name} 提交归档审批单，等待审核人核准`)
        window.dispatchEvent(new Event('pipeline:approval-updated'))
        setArchiveRequestTarget(null)
      } catch (err) {
        showToast('error', `提交归档审批失败: ${getErrorMessage(err)}`)
      } finally {
        setIsSubmittingArchiveRequest(false)
      }
    },
    [archiveRequestTarget, archiveReason, archiveConfirmMode, archiveConfirmNote, apiBase, token, showToast],
  )

  const handleSubmitRestoreRepo = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault()
      if (!restoreTarget) return
      if (!restoreReason.trim()) {
        showToast('error', '请填写恢复归档原因')
        return
      }
      setIsRestoringRepo(true)
      try {
        const res = await restoreManagedRepo(restoreTarget.id, restoreReason.trim(), { apiBase, token })
        if (res.sync_warning) {
          showToast('warning', `仓库已恢复活跃状态，部分同步提示：${res.sync_warning}`)
        } else {
          showToast('success', `已恢复代码仓 ${restoreTarget.name} 至活跃纳管状态`)
        }
        setRestoreTarget(null)
        fetchRepos(selectedGroup?.id)
      } catch (err) {
        showToast('error', `恢复归档失败: ${getErrorMessage(err)}`)
      } finally {
        setIsRestoringRepo(false)
      }
    },
    [restoreTarget, restoreReason, apiBase, token, showToast, fetchRepos, selectedGroup?.id],
  )

  const handleCreateComplianceExemption = useCallback(
    async (repoId: number, payload: { check_key: string; reason: string; expires_at: string }) => {
      try {
        await createRepoComplianceExemption(repoId, payload, { apiBase, token })
        showToast('success', '规则豁免已新增')
        await fetchRepoComplianceData(repoId)
      } catch (err) {
        showToast('error', `新增规则豁免失败: ${getErrorMessage(err)}`)
        throw err
      }
    },
    [apiBase, token, showToast, fetchRepoComplianceData],
  )

  const handleRenewComplianceExemption = useCallback(
    async (repoId: number, exemptionId: number, payload: { expires_at: string; reason: string }) => {
      try {
        await renewRepoComplianceExemption(repoId, exemptionId, payload, { apiBase, token })
        showToast('success', '豁免有效期续期成功')
        await fetchRepoComplianceData(repoId)
      } catch (err) {
        showToast('error', `豁免续期失败: ${getErrorMessage(err)}`)
        throw err
      }
    },
    [apiBase, token, showToast, fetchRepoComplianceData],
  )

  const handleRevokeComplianceExemption = useCallback(
    async (repoId: number, exemptionId: number) => {
      try {
        await deleteRepoComplianceExemption(repoId, exemptionId, { apiBase, token })
        showToast('success', '规则豁免已撤销')
        await fetchRepoComplianceData(repoId)
      } catch (err) {
        showToast('error', `撤销豁免失败: ${getErrorMessage(err)}`)
      }
    },
    [apiBase, token, showToast, fetchRepoComplianceData],
  )

  const handleOffboardRepos = useCallback(
    async (repoIds: number[]) => {
      if (repoIds.length === 0) return
      const linkedModuleCount = repoIds.reduce((sum, id) => {
        return sum + (linkageMap[String(id)]?.arch_modules?.length || 0)
      }, 0)

      const ok = await confirmDialog({
        title: `确定取消纳管选中的 ${repoIds.length} 个代码仓吗？`,
        content:
          linkedModuleCount > 0
            ? `取消纳管后，CodeBench 共享台账中的对应代码仓将被软停用（不会删除历史任务与数据）。注意：当前共有 ${linkedModuleCount} 个架构模块仍绑定在这些代码仓上。`
            : '取消纳管后，CodeBench 共享台账中的对应代码仓将被软停用（不会删除历史任务与数据），后续可随时重新纳管。',
        type: 'warning',
        confirmText: '确认取消纳管',
      })
      if (!ok) return

      const isSingle = repoIds.length === 1
      if (isSingle) setBusyActionRepoId(repoIds[0])
      else setIsBatchProcessing(true)

      try {
        const data = await offboardManagedReposFromBench(repoIds, { apiBase, token })
        if (data.sync_warning) {
          showToast('warning', data.sync_warning)
        } else {
          showToast('success', `已取消纳管 ${data.offboarded_count || repoIds.length} 个代码仓`)
        }
        if (!isSingle) setSelectedRepoIds([])
        fetchRepos(selectedGroup?.id)
      } catch (err) {
        showToast('error', getErrorMessage(err, '取消纳管失败'))
      } finally {
        if (isSingle) setBusyActionRepoId(null)
        else setIsBatchProcessing(false)
      }
    },
    [apiBase, token, linkageMap, confirmDialog, showToast, fetchRepos, selectedGroup?.id],
  )

  const handleRetrySync = useCallback(
    async (repoId: number) => {
      setBusyActionRepoId(repoId)
      try {
        await retryManagedRepoSync(repoId, { apiBase, token })
        showToast('success', '已成功同步至 CodeBench 台账')
        fetchRepos(selectedGroup?.id)
      } catch (err) {
        showToast('error', getErrorMessage(err, '重试同步失败'))
        fetchRepos(selectedGroup?.id)
      } finally {
        setBusyActionRepoId(null)
      }
    },
    [apiBase, token, showToast, fetchRepos, selectedGroup?.id],
  )

  const openEditDrawer = useCallback(
    (repo: ManagedRepository) => {
      if (activeRepo?.id === repo.id) {
        initEditFormForRepo(repo)
        setActiveTab('settings')
        return
      }
      handleOpenControlDrawer(repo, 'settings')
    },
    [activeRepo?.id, initEditFormForRepo, handleOpenControlDrawer],
  )

  const handleResetEditForm = useCallback(() => {
    if (activeRepo) {
      initEditFormForRepo(activeRepo)
    }
  }, [activeRepo, initEditFormForRepo])

  const handleSaveEditRepo = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault()
      if (!activeRepo) return
      setIsSavingEdit(true)
      try {
        const data = await updateManagedRepo(
          activeRepo.id,
          buildEditRepoPayload(editForm),
          {
            apiBase,
            token,
          },
        )
        if (data.sync_warning) {
          showToast('warning', `本地已保存，但同步 CodeBench 失败：${data.sync_warning}`)
        } else {
          showToast('success', `代码仓 "${activeRepo.name}" 元数据已更新`)
        }
        fetchRepos(selectedGroup?.id)
        fetchLinkageSummary()
      } catch (err) {
        showToast('error', getErrorMessage(err, '保存元数据失败'))
      } finally {
        setIsSavingEdit(false)
      }
    },
    [activeRepo, editForm, apiBase, token, showToast, fetchRepos, fetchLinkageSummary, selectedGroup?.id],
  )

  const openBatchEditDrawer = useCallback(() => {
    setBatchProductID('')
    setBatchEditForm(INITIAL_BATCH_EDIT_FORM)
    setShowBatchEditDrawer(true)
  }, [])

  const handleSaveBatchEdit = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault()
      if (selectedRepoIds.length === 0) return
      const hasAnyField = Object.values(batchEditForm.enabled).some(Boolean)
      if (!hasAnyField) {
        showToast('error', '请至少勾选一个需要批量修订的字段')
        return
      }
      setIsSavingBatchEdit(true)
      try {
        const payload = buildBatchEditPayload(selectedRepoIds, batchEditForm)
        const data = await batchUpdateManagedRepos(payload, { apiBase, token })
        if (data.sync_warning) {
          showToast('warning', `批量保存成功，但部分推送 CodeBench 失败：${data.sync_warning}`)
        } else {
          showToast('success', `已批量修订 ${selectedRepoIds.length} 个代码仓元数据`)
        }
        setShowBatchEditDrawer(false)
        setSelectedRepoIds([])
        fetchRepos(selectedGroup?.id)
      } catch (err) {
        showToast('error', getErrorMessage(err, '批量修订失败'))
      } finally {
        setIsSavingBatchEdit(false)
      }
    },
    [selectedRepoIds, batchEditForm, apiBase, token, showToast, fetchRepos, selectedGroup?.id],
  )

  const handleSubmitArchBindApproval = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault()
      if (!activeRepo) return
      const existingBoundIds = (linkageMap[String(activeRepo.id)]?.arch_modules || []).map(
        m => m.id,
      )
      const built = buildArchBindApprovalPayload(
        {
          repo_id: activeRepo.id,
          arch_bind_mode: bindArchMode,
          arch_bindings: bindArchBindings,
          existing_bound_ids: existingBoundIds,
          tags: bindExemptTags,
          exempt_reason: bindExemptReason,
          sync_to_bench: bindExemptSyncToBench,
          owner_id: !activeRepo.owner_id ? bindOwnerId : undefined,
          department_id: !activeRepo.department_id ? bindDepartmentId : undefined,
          reason: bindReason,
        },
        archTree,
        exemptRepoTags,
      )
      if (built.error || !built.payload) {
        showToast('error', built.error || '表单校验失败')
        return
      }

      setIsSubmittingArchBind(true)
      try {
        await createManagedApproval(built.payload, { apiBase, token })
        const isBenchManaged = isBenchRepoManaged(linkageMap[String(activeRepo.id)]?.bench_repo)
        const successMsg =
          bindArchMode === 'exempt'
            ? bindExemptSyncToBench || isBenchManaged
              ? `已提交「${activeRepo.name}」豁免绑定申请，审核通过后将写入豁免标签并同步纳管至 CodeBench`
              : `已提交「${activeRepo.name}」豁免绑定申请，审核通过后将写入豁免标签`
            : `已提交「${activeRepo.name}」架构绑定申请，审核通过后将自动纳管至 CodeBench`
        showToast('success', successMsg)
        setBindArchMode('existing')
        setBindArchBindings([])
        setBindExemptTags('')
        setBindExemptReason('')
        setBindExemptSyncToBench(true)
        setBindOwnerId('')
        setBindDepartmentId('')
        setBindReason('')
        fetchLinkageSummary()
        fetchArchTree()
        window.dispatchEvent(new CustomEvent('pipeline:approval-updated'))
      } catch (err) {
        showToast('error', getErrorMessage(err, '提交绑定申请失败'))
      } finally {
        setIsSubmittingArchBind(false)
      }
    },
    [
      activeRepo,
      linkageMap,
      bindArchMode,
      bindArchBindings,
      bindExemptTags,
      bindExemptReason,
      bindExemptSyncToBench,
      bindOwnerId,
      bindDepartmentId,
      bindReason,
      archTree,
      exemptRepoTags,
      apiBase,
      token,
      showToast,
      fetchLinkageSummary,
      fetchArchTree,
    ],
  )

  const handleSyncGroup = useCallback(async () => {
    if (!selectedGroup) return

    const ok = await confirmDialog({
      title: `同步组 "${selectedGroup.name}"`,
      content: `确定要同步组 "${selectedGroup.name}" 吗？\n系统将在后台进行递归同步，差量更新所有子组和代码仓，并更新其对应的分支数据。`,
      type: 'info',
      confirmText: '确认同步',
    })
    if (!ok) return

    setIsSyncingGroup(true)
    syncManagedGroup(selectedGroup.id, { apiBase, token })
      .then(data => {
        showToast('success', data.message || '同步任务已成功提交到后台处理队列，系统正在同步中...')
        fetchGroups()
      })
      .catch(err => showToast('error', `同步组失败: ${getErrorMessage(err, '同步请求失败')}`))
      .finally(() => setIsSyncingGroup(false))
  }, [selectedGroup, confirmDialog, apiBase, token, showToast, fetchGroups])

  const handleToggleGroupHide = useCallback(
    (group: ManagedGroup) => {
      toggleManagedGroupHide(group.id, { apiBase, token })
        .then(data => {
          const nextHide = !!data.is_hidden
          showToast('success', nextHide ? `已隐藏组 "${group.name}"` : `已取消隐藏组 "${group.name}"`)
          if (selectedGroup?.id === group.id) {
            setSelectedGroup({
              ...selectedGroup,
              is_hidden: nextHide,
            })
          }
          setGroups(prev => prev.map(g => (g.id === group.id ? { ...g, is_hidden: nextHide } : g)))
          fetchGroups()
        })
        .catch(err => showToast('error', `操作失败: ${getErrorMessage(err)}`))
    },
    [apiBase, token, showToast, selectedGroup, setSelectedGroup, setGroups, fetchGroups],
  )

  const handleDeleteGroup = useCallback(
    async (group: ManagedGroup) => {
      const ok = await confirmDialog({
        title: '移除根组',
        content: `⚠️ 确定要从系统移除根组 "${group.name}" 及其下属的所有子组、代码仓和监控数据吗？此操作无法撤销！`,
        type: 'danger',
        confirmText: '确认移除',
      })
      if (!ok) return

      deleteManagedGroup(group.id, { apiBase, token })
        .then(() => {
          showToast('success', `已成功移除根组 "${group.name}"`)
          if (selectedGroup?.id === group.id) {
            setSelectedGroup(null)
          }
          fetchGroups()
          fetchRepos()
        })
        .catch(err => showToast('error', `移除失败: ${getErrorMessage(err, '移除根组失败')}`))
    },
    [confirmDialog, apiBase, token, showToast, selectedGroup?.id, setSelectedGroup, fetchGroups, fetchRepos],
  )

  const handleCreateGroup = useCallback(
    (e: React.FormEvent) => {
      e.preventDefault()
      if (!newGroupName || !newGroupPath) return

      createManagedGroup(
        {
          name: newGroupName,
          path: newGroupPath,
          parent_id: null,
        },
        { apiBase, token },
      )
        .then(() => {
          showToast('success', `根组 "${newGroupName}" 引入成功！`)
          setShowGroupModal(false)
          setNewGroupName('')
          setNewGroupPath('')
          fetchGroups()
        })
        .catch(err => showToast('error', getErrorMessage(err, '引入组失败')))
    },
    [newGroupName, newGroupPath, apiBase, token, showToast, fetchGroups],
  )

  const resetRepoForm = useCallback(() => {
    setShowRepoModal(false)
    setNewRepoName('')
    setNewRepoGroup(0)
    setNewRepoOwnerID('')
    setOwnerSearchQuery('')
    setShowOwnerDropdown(false)
    setNewRepoProductID(systemProducts.length === 1 ? systemProducts[0].id : '')
    setNewRepoSubsystemID('')
    setNewRepoDepartmentID('')
    setNewRepoLanguage('C')
    setNewRepoMachineTypes(['SCH'])
    setNewRepoTags('')
    setNewRepoDescription('')
    setNewRepoDefaultBranch('master')
    setNewRepoArchBindMode('existing')
    setNewRepoExemptReason('')
    setNewRepoExemptSyncToBench(true)
    setNewRepoArchBindings([])
  }, [systemProducts])

  const openCreateRepoDrawer = useCallback(
    (draft?: RepoCreateDraft) => {
      if (groups.length === 0) {
        showToast('error', '系统中暂无嵌套组，请先联系管理员创建顶层组！')
        return
      }
      if (draft) {
        setNewRepoGroup(draft.managed_group_id || selectedGroup?.id || groups[0]?.id || 0)
        setNewRepoName(draft.repo_name)
        setNewRepoDefaultBranch(draft.default_branch)
        setNewRepoOwnerID(draft.owner_id)
        setNewRepoDepartmentID(draft.department_id)
        setNewRepoProductID(draft.product_id)
        setNewRepoSubsystemID(draft.subsystem_id)
        setNewRepoLanguage(draft.language)
        setNewRepoMachineTypes(draft.machine_types)
        setNewRepoTags(draft.tags)
        setNewRepoDescription(draft.description)
        setNewRepoArchBindMode(draft.arch_bind_mode === 'exempt' ? 'exempt' : 'existing')
        setNewRepoExemptReason(draft.exempt_reason || '')
        setNewRepoExemptSyncToBench(draft.sync_to_bench ?? true)
        setNewRepoArchBindings(draft.arch_bindings)
      } else {
        setNewRepoGroup(selectedGroup?.id || groups[0]?.id || 0)
        setNewRepoArchBindMode('existing')
        setNewRepoExemptReason('')
        setNewRepoExemptSyncToBench(true)
      }
      fetchArchTree()
      setShowRepoModal(true)
    },
    [groups, selectedGroup?.id, showToast, fetchArchTree],
  )

  const handleCreateRepo = useCallback(
    (e: React.FormEvent) => {
      e.preventDefault()
      const built = buildRepoCreateApprovalPayload(
        {
          managed_group_id: newRepoGroup,
          repo_name: newRepoName,
          default_branch: newRepoDefaultBranch,
          owner_id: newRepoOwnerID,
          department_id: newRepoDepartmentID,
          language: newRepoLanguage,
          machine_types: newRepoMachineTypes,
          tags: newRepoTags,
          description: newRepoDescription,
          arch_bind_mode: newRepoArchBindMode,
          exempt_reason: newRepoExemptReason,
          sync_to_bench: newRepoArchBindMode === 'exempt' ? newRepoExemptSyncToBench : true,
          arch_bindings: newRepoArchBindings,
        },
        archTree,
        exemptRepoTags,
      )
      if (built.error || !built.payload) {
        showToast('error', built.error || '表单校验失败')
        return
      }

      setIsSubmittingCreateRepo(true)
      createManagedApproval(built.payload, { apiBase, token })
        .then(() => {
          showToast('success', `代码仓 "${newRepoName}" 创建申请单已成功提交！等待审核人核准。`)
          resetRepoForm()
          fetchArchTree()
        })
        .catch(err => showToast('error', getErrorMessage(err, '提交申请单失败')))
        .finally(() => setIsSubmittingCreateRepo(false))
    },
    [
      newRepoName,
      newRepoGroup,
      newRepoOwnerID,
      newRepoDepartmentID,
      newRepoLanguage,
      newRepoMachineTypes,
      newRepoTags,
      newRepoDescription,
      newRepoDefaultBranch,
      newRepoArchBindMode,
      newRepoExemptReason,
      newRepoExemptSyncToBench,
      newRepoArchBindings,
      archTree,
      exemptRepoTags,
      apiBase,
      token,
      showToast,
      resetRepoForm,
      fetchArchTree,
    ],
  )

  const handleCreateBranch = useCallback(
    (e: React.FormEvent) => {
      e.preventDefault()
      if (!activeRepo || !newBranchName) return

      if (!newBranchName.startsWith('feature')) {
        setBranchNameError(
          '警告：受保护开发分支必须以 "feature" 前缀开头 (例如 feature-auth 或 feature/auth)',
        )
        return
      }
      setBranchNameError('')
      setIsCreatingBranch(true)

      createManagedRepoBranch(
        activeRepo.id,
        {
          branch_name: newBranchName,
          source_branch: newBranchSource,
        },
        { apiBase, token },
      )
        .then(data => {
          if (data.warning) {
            showToast('warning', `分支已拉取，但分支保护规则自动下发失败: ${data.warning}`)
          } else {
            showToast('success', `分支 "${newBranchName}" 创建并锁定保护规则成功！`)
          }
          setShowBranchModal(false)
          setNewBranchName('')
          fetchBranchAudits(activeRepo.id, branchStatusFilter)
        })
        .catch(err => showToast('error', getErrorMessage(err, '分支拉取失败')))
        .finally(() => setIsCreatingBranch(false))
    },
    [
      activeRepo,
      newBranchName,
      newBranchSource,
      apiBase,
      token,
      showToast,
      fetchBranchAudits,
      branchStatusFilter,
    ],
  )

  return {
    activeRepo,
    branches,
    branchStatusFilter,
    setBranchStatusFilter,
    auditingRepoId,
    selectedBranchNames,
    setSelectedBranchNames,
    isCleaningBranches,
    activeTab,
    setActiveTab,
    complianceReport,
    complianceHistory,
    remediationLogs,
    complianceExemptions,
    isLoadingCompliance,
    isAuditingCompliance,
    remediationModalOpen,
    remediationPlan,
    remediationResult,
    isLoadingRemediationPlan,
    isApplyingRemediation,
    rollingBackLogId,
    repoMembers,
    isLoadingRepoMembers,
    repoMembersError,
    fetchRepoMembers,
    selectedRepoIds,
    setSelectedRepoIds,
    busyActionRepoId,
    isBatchProcessing,
    isSyncingGroup,
    editProductID,
    setEditProductID,
    editForm,
    setEditForm,
    editMemberQuery,
    setEditMemberQuery,
    isSavingEdit,
    handleResetEditForm,
    showBatchEditDrawer,
    setShowBatchEditDrawer,
    batchProductID,
    setBatchProductID,
    batchEditForm,
    setBatchEditForm,
    isSavingBatchEdit,
    bindArchMode,
    setBindArchMode,
    bindArchBindings,
    setBindArchBindings,
    bindExemptTags,
    setBindExemptTags,
    bindExemptReason,
    setBindExemptReason,
    bindExemptSyncToBench,
    setBindExemptSyncToBench,
    bindOwnerId,
    setBindOwnerId,
    bindDepartmentId,
    setBindDepartmentId,
    bindReason,
    setBindReason,
    isSubmittingArchBind,
    unmergedCleanupModalBranches,
    setUnmergedCleanupModalBranches,
    unmergedCleanupConfirmInput,
    setUnmergedCleanupConfirmInput,
    showGroupModal,
    setShowGroupModal,
    showRepoModal,
    showBranchModal,
    setShowBranchModal,
    newGroupName,
    setNewGroupName,
    newGroupPath,
    setNewGroupPath,
    newRepoName,
    setNewRepoName,
    newRepoGroup,
    setNewRepoGroup,
    newRepoOwnerID,
    setNewRepoOwnerID,
    ownerSearchQuery,
    setOwnerSearchQuery,
    showOwnerDropdown,
    setShowOwnerDropdown,
    newRepoSubsystemID,
    setNewRepoSubsystemID,
    newRepoProductID,
    setNewRepoProductID,
    newRepoDepartmentID,
    setNewRepoDepartmentID,
    newRepoLanguage,
    setNewRepoLanguage,
    newRepoMachineTypes,
    setNewRepoMachineTypes,
    newRepoTags,
    setNewRepoTags,
    newRepoDescription,
    setNewRepoDescription,
    newRepoDefaultBranch,
    setNewRepoDefaultBranch,
    newRepoArchBindMode,
    setNewRepoArchBindMode,
    newRepoExemptReason,
    setNewRepoExemptReason,
    newRepoExemptSyncToBench,
    setNewRepoExemptSyncToBench,
    newRepoArchBindings,
    setNewRepoArchBindings,
    isSubmittingCreateRepo,
    archiveRequestTarget,
    setArchiveRequestTarget,
    archiveReason,
    setArchiveReason,
    archiveConfirmMode,
    setArchiveConfirmMode,
    archiveConfirmNote,
    setArchiveConfirmNote,
    isSubmittingArchiveRequest,
    handleSubmitArchiveApprovalRequest,
    restoreTarget,
    setRestoreTarget,
    restoreReason,
    setRestoreReason,
    isRestoringRepo,
    handleSubmitRestoreRepo,
    handleCreateComplianceExemption,
    handleRenewComplianceExemption,
    handleRevokeComplianceExemption,
    newBranchName,
    setNewBranchName,
    newBranchSource,
    setNewBranchSource,
    branchNameError,
    setBranchNameError,
    isCreatingBranch,
    fetchBranchAudits,
    handleOpenControlDrawer,
    handleDrawerTabChange,
    handleCloseControlDrawer,
    handleTriggerAudit,
    handleTriggerComplianceAudit,
    handleOpenRemediationModal,
    handleCloseRemediationModal,
    handleApplyRemediation,
    handleRollbackRemediation,
    oauthStatus,
    fetchOAuthStatus,
    handleAuthorizeCodeHubOAuth,
    handleRevokeCodeHubOAuth,
    isRevokingOAuth,
    handleNotifyOwner,
    handleCleanupBranches,
    handleConfirmUnmergedCleanup,
    handleToggleRepoArchive,
    handleOffboardRepos,
    handleRetrySync,
    openEditDrawer,
    handleSaveEditRepo,
    openBatchEditDrawer,
    handleSaveBatchEdit,
    handleSubmitArchBindApproval,
    handleSyncGroup,
    handleToggleGroupHide,
    handleDeleteGroup,
    handleCreateGroup,
    resetRepoForm,
    openCreateRepoDrawer,
    handleCreateRepo,
    handleCreateBranch,
  }
}
