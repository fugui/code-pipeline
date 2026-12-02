import React, { useState, useEffect, useCallback, useMemo, useRef } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import {
  Pagination,
  usePagination,
  Drawer,
  Modal,
  useToast,
  useConfirm,
  useOutsideClick,
  EmptyState,
  DepartmentTreeSelect,
  getDepartmentDisplayPath,
  getShortDepartmentPath,
  type Department,
} from '@code/common'

import { 
  GitBranch, Folder, Plus, FolderPlus, Info, Search, Users, AlertCircle, RefreshCw, Send, ChevronRight, ChevronDown, Eye, EyeOff, Trash2, Zap, X, Archive, ExternalLink, Link2, Layers, Edit3, CheckCircle2, AlertTriangle, RotateCcw
} from 'lucide-react'
import {
  buildBatchEditPayload,
  buildEditRepoPayload,
  computeManagedRepoLinkageStats,
  matchesLinkageFilter,
  parseManagedRepoDeepLink,
  type BatchEditManagedRepoForm,
  type EditManagedRepoForm,
  type LinkageFilterKey,
  type ManagedDrawerTab,
  type ManagedRepoLinkageItem,
} from '../utils/managedRepoLinkage'
import './ManagedRepos.css'



interface ManagedGroup {
  id: number
  name: string
  path: string
  full_path: string
  parent_id?: number
  synced_at?: string
  is_hidden?: boolean
}

interface ManagedRepository {
  id: number
  managed_group_id: number
  group?: ManagedGroup
  name: string
  ssh_url: string
  http_url: string
  owner_id: number
  owner?: { id: number; name?: string; username?: string; email?: string }
  department_id?: number
  department?: Department
  subsystem_id?: number
  subsystem?: { id: number; name: string; identifier?: string; parent_id?: number | null; parent?: { id: number; name: string } }
  language?: string
  machine_type?: string
  tags?: string
  description?: string
  default_branch?: string
  is_active: boolean
  is_archived?: boolean
  is_hidden?: boolean
  related_members?: string[]
  sync_to_bench?: boolean
  bench_sync_status?: string
  bench_sync_error?: string
  bench_synced_at?: string
  webhook_registered: boolean
  branch_count?: number
  active_count?: number
  stale_unmerged_count?: number
  stale_merged_count?: number
  last_commit_time?: string
  created_at: string
}

interface BranchMonitor {
  id: number
  managed_repository_id: number
  branch_name: string
  last_commit_hash: string
  last_commit_time: string
  last_author: string
  is_merged: boolean
  is_protected: boolean
  status: 'active' | 'merged_stale' | 'unmerged_stale'
}

interface TreeNode {
  group: ManagedGroup
  children: TreeNode[]
}

const sortGroupsAsTree = (flatGroups: ManagedGroup[]): ManagedGroup[] => {
  const groupMap: Record<number, TreeNode> = {}
  flatGroups.forEach(g => {
    groupMap[g.id] = { group: g, children: [] }
  })

  const roots: TreeNode[] = []
  
  flatGroups.forEach(g => {
    const node = groupMap[g.id]
    if (g.parent_id && groupMap[g.parent_id]) {
      groupMap[g.parent_id].children.push(node)
    } else {
      roots.push(node)
    }
  })

  const sortNodes = (nodes: TreeNode[]) => {
    nodes.sort((a, b) => a.group.name.localeCompare(b.group.name))
    nodes.forEach(n => sortNodes(n.children))
  }
  sortNodes(roots)

  const result: ManagedGroup[] = []
  const dfs = (node: TreeNode) => {
    result.push(node.group)
    node.children.forEach(dfs)
  }
  roots.forEach(dfs)

  return result
}

const isAnyAncestorHidden = (group: ManagedGroup, allGroups: ManagedGroup[]): boolean => {
  let current: ManagedGroup | undefined = group
  while (current && current.parent_id) {
    const parent: ManagedGroup | undefined = allGroups.find(g => g.id === current?.parent_id)
    if (parent && parent.is_hidden) {
      return true
    }
    current = parent
  }
  return false
}

interface ManagedReposProps {
  isAdmin?: boolean
  isEmbedded?: boolean
  canManageArch?: boolean
  apiBase: string
  token: string
}

interface ArchElementOption {
  id: number
  identifier: string
  name_cn: string
  name_en: string
  type: 'product' | 'subsystem' | 'group' | 'module' | string
  parent_id: number | null
  repo_id: number | null
  fd_code?: string
  subdirectory?: string
  build_dir?: string
}

export const ManagedRepos: React.FC<ManagedReposProps> = ({
  isAdmin = true,
  isEmbedded = false,
  canManageArch = false,
  apiBase,
  token,
}) => {
  const navigate = useNavigate()
  const confirm = useConfirm()
  const formatLastCommitTime = (timeStr?: string) => {
    if (!timeStr || timeStr.startsWith('0001-01-01')) return '-'
    try {
      const date = new Date(timeStr)
      if (date.getFullYear() <= 1970) return '-'
      return date.toLocaleString('zh-CN', { hour12: false }).replace(/:\d{2}$/, '')
    } catch {
      return '-'
    }
  }

  // Lists
  const [groups, setGroups] = useState<ManagedGroup[]>([])
  const [repos, setRepos] = useState<ManagedRepository[]>([])
  const [selectedGroup, setSelectedGroup] = useState<ManagedGroup | null>(null)
  
  // Audits state for active repo
  const [activeRepo, setActiveRepo] = useState<ManagedRepository | null>(null)
  const [branches, setBranches] = useState<BranchMonitor[]>([])
  const [branchStatusFilter, setBranchStatusFilter] = useState<string>('all')
  const [isAuditing, setIsAuditing] = useState(false)
  const [selectedBranchNames, setSelectedBranchNames] = useState<string[]>([])
  const [isCleaningBranches, setIsCleaningBranches] = useState(false)
  const [activeTab, setActiveTab] = useState<ManagedDrawerTab>('branches')

  // 三端关联与批量操作状态
  const [linkageMap, setLinkageMap] = useState<Record<string, ManagedRepoLinkageItem>>({})
  const [linkageFilter, setLinkageFilter] = useState<LinkageFilterKey>('all')
  const [selectedRepoIds, setSelectedRepoIds] = useState<number[]>([])
  const [busyActionRepoId, setBusyActionRepoId] = useState<number | null>(null)
  const [isBatchProcessing, setIsBatchProcessing] = useState(false)

  // 单个/批量编辑元数据抽屉状态
  const [editingRepo, setEditingRepo] = useState<ManagedRepository | null>(null)
  const [editProductID, setEditProductID] = useState<number | ''>('')
  const [editForm, setEditForm] = useState<EditManagedRepoForm>({
    owner_id: '',
    department_id: '',
    subsystem_id: '',
    default_branch: 'master',
    language: 'C',
    machine_types: [],
    tags: '',
    related_members: [],
    description: '',
    sync_to_bench: false,
  })
  const [editMemberQuery, setEditMemberQuery] = useState('')
  const [isSavingEdit, setIsSavingEdit] = useState(false)

  const [showBatchEditDrawer, setShowBatchEditDrawer] = useState(false)
  const [batchProductID, setBatchProductID] = useState<number | ''>('')
  const [batchEditForm, setBatchEditForm] = useState<BatchEditManagedRepoForm>({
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
  })
  const [isSavingBatchEdit, setIsSavingBatchEdit] = useState(false)

  // 管控抽屉「台账与架构」快捷绑定状态
  const [archElements, setArchElements] = useState<ArchElementOption[]>([])
  const [archBindMode, setArchBindMode] = useState<'existing' | 'create'>('existing')
  const [archBindTargetId, setArchBindTargetId] = useState<number | ''>('')
  const [archBindSubdir, setArchBindSubdir] = useState('')
  const [archBindBuildDir, setArchBindBuildDir] = useState('')
  const [archNewParentId, setArchNewParentId] = useState<number | ''>('')
  const [archNewIdentifier, setArchNewIdentifier] = useState('')
  const [archNewNameCn, setArchNewNameCn] = useState('')
  const [archNewNameEn, setArchNewNameEn] = useState('')
  const [archNewFdCode, setArchNewFdCode] = useState('')
  const [isBindingArch, setIsBindingArch] = useState(false)

  const deepLinkHandledRef = useRef<string | null>(null)
  const deepLinkArchiveRetryRef = useRef<number | null>(null)
  const ownerPickerRef = useRef<HTMLDivElement>(null)
  useOutsideClick(ownerPickerRef, () => setShowOwnerDropdown(false))
  
  // ACL state for active target
  const [acls, setAcls] = useState<any[]>([])
  const [showAddAclModal, setShowAddAclModal] = useState(false)
  const [aclTargetType, setAclTargetType] = useState<'group' | 'repository'>('repository')
  const [aclTargetID, setAclTargetID] = useState<number>(0)
  
  // Search & 架构两级筛选
  const [repoSearchQuery, setRepoSearchQuery] = useState('')
  const [filterProductID, setFilterProductID] = useState<string>('')
  const [filterSubsystemID, setFilterSubsystemID] = useState<string>('')
  const [groupSearchQuery, setGroupSearchQuery] = useState('')
  const [showHidden, setShowHidden] = useState(false)

  // Sort & Pagination states
  const [searchParams, setSearchParams] = useSearchParams()
  const [sortField, setSortField] = useState<'name' | 'branch_count' | 'last_commit_time' | null>(null)
  const [sortOrder, setSortOrder] = useState<'asc' | 'desc'>('asc')
  const { page: currentPage, pageSize, setPage: setCurrentPage } = usePagination({ defaultPageSize: 15 })
  const [hasInitialized, setHasInitialized] = useState(false)

  const handleSort = (field: 'name' | 'branch_count' | 'last_commit_time') => {
    if (sortField === field) {
      setSortOrder(prev => prev === 'asc' ? 'desc' : 'asc')
    } else {
      setSortField(field)
      setSortOrder('asc')
    }
    setCurrentPage(1)
  }

  // 监听并同步 URL 参数变化到组件 State（Single Source of Truth 还原）
  useEffect(() => {
    const paramGroupId = searchParams.get('group_id')

    // 同步 selectedGroup 与数据拉取
    if (paramGroupId) {
      const groupId = Number(paramGroupId)
      if (!isNaN(groupId)) {
        if (groups.length > 0) {
          const found = groups.find(g => g.id === groupId)
          if (found) {
            if (selectedGroup?.id !== found.id) {
              setSelectedGroup(found)
              fetchRepos(found.id)
            }
          } else {
            setSelectedGroup(null)
            fetchRepos(undefined)
          }
        }
      }
    } else {
      if (selectedGroup !== null || !hasInitialized) {
        setSelectedGroup(null)
        fetchRepos(undefined)
        setHasInitialized(true)
      }
    }
  }, [searchParams, groups, hasInitialized])

  // 在搜索词改变时，重置 URL 页码为 1
  useEffect(() => {
    if (searchParams.get('page') !== '1' && repoSearchQuery !== '') {
      const newParams = new URLSearchParams(searchParams)
      newParams.set('page', '1')
      setSearchParams(newParams)
    }
  }, [repoSearchQuery])

  // Modals visibility
  const [showGroupModal, setShowGroupModal] = useState(false)
  const [showRepoModal, setShowRepoModal] = useState(false)
  const [showBranchModal, setShowBranchModal] = useState(false)

  // Form states
  const [newGroupName, setNewGroupName] = useState('')
  const [newGroupPath, setNewGroupPath] = useState('')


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
  const [newRepoSyncToBench, setNewRepoSyncToBench] = useState(true)

  // System linked options (Users, Departments, Products, Subsystems)
  interface SystemUserOption {
    id: number
    name: string
    username: string
    email: string
    employee_id?: string
    department_id?: number
    department_name?: string
  }
  interface SystemNamedOption {
    id: number
    name: string
    identifier?: string
    parent_id?: number | null
    product_name?: string
  }
  const [systemUsers, setSystemUsers] = useState<SystemUserOption[]>([])
  const [systemDepartments, setSystemDepartments] = useState<Department[]>([])
  const [systemProducts, setSystemProducts] = useState<SystemNamedOption[]>([])
  const [systemSubsystems, setSystemSubsystems] = useState<SystemNamedOption[]>([])

  // 当选择“责任人”后，若“所属部门”当前没有值，默认填上责任人所在的部门
  useEffect(() => {
    if (newRepoOwnerID !== '' && newRepoOwnerID !== 0) {
      const ownerObj = systemUsers.find(u => u.id === Number(newRepoOwnerID))
      if (ownerObj && ownerObj.department_id) {
        setNewRepoDepartmentID(prev => (!prev || prev === 0 ? (ownerObj.department_id || '') : prev))
      }
    }
  }, [newRepoOwnerID, systemUsers])

  const getCurrentUser = (): { id?: number; name?: string; email?: string } | null => {
    try {
      const userStr = localStorage.getItem('user') || localStorage.getItem('userInfo')
      if (userStr) {
        const u = JSON.parse(userStr)
        if (u.id || u.email) return u
      }
    } catch (_) { /* ignore */ }

    if (token) {
      try {
        const payload = JSON.parse(atob(token.split('.')[1]))
        const uid = payload.user_id || payload.id || payload.sub
        if (uid) {
          const found = systemUsers.find(u => u.id === Number(uid) || (payload.email && u.email === payload.email))
          if (found) return found
          return { id: Number(uid), name: payload.name || payload.username || '当前用户', email: payload.email }
        }
      } catch (_) { /* ignore */ }
    }
    return null
  }
  const currentUser = getCurrentUser()

  const fetchSystemOptions = () => {
    fetch(`${apiBase}/system-options`, {
      headers: { 'Authorization': `Bearer ${token}` }
    })
    .then(res => res.json())
    .then(data => {
      if (data.users && Array.isArray(data.users)) setSystemUsers(data.users)
      if (data.departments && Array.isArray(data.departments)) setSystemDepartments(data.departments)
      if (data.products && Array.isArray(data.products)) {
        setSystemProducts(data.products)
        if (data.products.length === 1) {
          setNewRepoProductID(prev => (prev === '' ? data.products[0].id : prev))
        }
      }
      if (data.subsystems && Array.isArray(data.subsystems)) setSystemSubsystems(data.subsystems)
    })
    .catch(err => console.error('Failed to fetch system options:', err))
  }

  const resetRepoForm = () => {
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
    setNewRepoSyncToBench(true)
  }

  const [newBranchName, setNewBranchName] = useState('')
  const [newBranchSource, setNewBranchSource] = useState('master')
  const [branchNameError, setBranchNameError] = useState('')
  const [isCreatingBranch, setIsCreatingBranch] = useState(false)

  const [newAclPrincipalType, setNewAclPrincipalType] = useState<'user' | 'user_group'>('user')
  const [newAclPrincipalID, setNewAclPrincipalID] = useState<number>(0)
  const [newAclPrincipalName, setNewAclPrincipalName] = useState('')
  const [newAclLevel, setNewAclLevel] = useState<number>(30) // Default Developer

  const [isSyncingGroup, setIsSyncingGroup] = useState(false)

  // Unified Toast message Hook
  const { showToast: toast } = useToast()
  const showToast = useCallback((type: 'success' | 'error' | 'warning', text: string) => {
    toast(text, type)
  }, [toast])

  const [expandedGroups, setExpandedGroups] = useState<Record<number, boolean>>({})

  const isGroupVisible = (g: ManagedGroup) => {
    let parentId = g.parent_id
    while (parentId) {
      const parent = groups.find(x => x.id === parentId)
      if (!parent) break
      if (!expandedGroups[parentId]) {
        return false
      }
      parentId = parent.parent_id
    }
    return true
  }

  const toggleGroupExpand = (groupId: number, e: React.MouseEvent) => {
    e.stopPropagation()
    setExpandedGroups(prev => ({
      ...prev,
      [groupId]: !prev[groupId]
    }))
  }

  useEffect(() => {
    fetchGroups()
    fetchSystemOptions()
  }, [])

  const fetchGroups = () => {
    fetch(`${apiBase}/managed-groups`, {
      headers: { 'Authorization': `Bearer ${token}` }
    })
    .then(res => res.json())
    .then(data => {
      setGroups(Array.isArray(data) ? data : [])
    })
    .catch(err => showToast('error', `获取 Group 失败: ${err.message}`))
  }

  const [showArchived, setShowArchived] = useState(false)

  const fetchLinkageSummary = useCallback(() => {
    fetch(`${apiBase}/managed-repos/linkage-summary?include_hidden=true`, {
      headers: { 'Authorization': `Bearer ${token}` }
    })
    .then(res => (res.ok ? res.json() : null))
    .then(data => {
      if (data && data.items && typeof data.items === 'object') {
        setLinkageMap(data.items)
      }
    })
    .catch(err => console.error('Failed to fetch linkage summary:', err))
  }, [apiBase, token])

  const fetchRepos = useCallback((groupId?: number, includeArchivedOverride?: boolean) => {
    const incArchived = includeArchivedOverride !== undefined ? includeArchivedOverride : showArchived
    let url = `${apiBase}/managed-repos?include_archived=${incArchived}`
    if (groupId) {
      url += `&group_id=${groupId}`
    }
    fetch(url, {
      headers: { 'Authorization': `Bearer ${token}` }
    })
    .then(res => res.json())
    .then(data => setRepos(Array.isArray(data) ? data : []))
    .catch(err => showToast('error', `获取 Repo 失败: ${err.message}`))

    fetchLinkageSummary()
  }, [apiBase, token, showArchived, showToast, fetchLinkageSummary])

  // 同步打开中的管控抽屉实体，确保修订或重试后抽屉内元数据实时刷新
  useEffect(() => {
    if (!activeRepo) return
    const updated = repos.find(r => r.id === activeRepo.id)
    if (updated && updated !== activeRepo) {
      setActiveRepo(updated)
    }
  }, [repos, activeRepo])

  const fetchArchElementsForDrawer = useCallback(() => {
    if (!isEmbedded) return
    fetch('/api/arch-elements', {
      headers: {
        'Authorization': `Bearer ${token}`,
        'X-Portal-Request': 'true',
      },
    })
    .then(res => (res.ok ? res.json() : []))
    .then(data => {
      setArchElements(Array.isArray(data) ? data : [])
    })
    .catch(err => console.error('Failed to fetch arch elements:', err))
  }, [isEmbedded, token])

  // Load ACL local configuration
  const fetchAcls = useCallback((_targetType: 'group' | 'repository', _targetId: number) => {
    setAcls([
      { id: 1, principal_type: 'user', principal_name: '架构师B (arch-b)', access_level: 50, sync_status: 'synced', updated_at: '2026-07-17 12:00' },
      { id: 2, principal_type: 'user_group', principal_name: '研发一部前端组 (fe-group)', access_level: 30, sync_status: 'synced', updated_at: '2026-07-17 14:30' },
      { id: 3, principal_type: 'user', principal_name: '开发者C (dev-c)', access_level: 30, sync_status: 'synced', updated_at: '2026-07-17 15:10' }
    ])
  }, [])

  const handleOpenAclManager = useCallback((type: 'group' | 'repository', targetId: number) => {
    setAclTargetType(type)
    setAclTargetID(targetId)
    fetchAcls(type, targetId)
  }, [fetchAcls])

  const handleOpenControlDrawer = useCallback((repo: ManagedRepository, targetTab: ManagedDrawerTab = 'branches') => {
    setActiveRepo(repo)
    fetchBranchAudits(repo.id)
    handleOpenAclManager('repository', repo.id)
    setActiveTab(targetTab)
    if (targetTab === 'links') {
      fetchArchElementsForDrawer()
    }
  }, [fetchArchElementsForDrawer, handleOpenAclManager])

  const handleCloseControlDrawer = () => {
    setActiveRepo(null)
    if (searchParams.has('repo_id') || searchParams.has('tab')) {
      const next = new URLSearchParams(searchParams)
      next.delete('repo_id')
      next.delete('tab')
      setSearchParams(next, { replace: true })
      deepLinkHandledRef.current = null
      deepLinkArchiveRetryRef.current = null
    }
  }

  // 支持从外部系统通过 ?repo_id=<id>&tab=links 深链直达指定仓库管控抽屉
  useEffect(() => {
    const deepLink = parseManagedRepoDeepLink(searchParams)
    if (!deepLink) {
      deepLinkHandledRef.current = null
      deepLinkArchiveRetryRef.current = null
      return
    }
    const key = `${deepLink.repoId}:${deepLink.tab}`
    if (deepLinkHandledRef.current === key) return

    const found = repos.find(r => r.id === deepLink.repoId)
    if (found) {
      deepLinkHandledRef.current = key
      handleOpenControlDrawer(found, deepLink.tab)
      return
    }

    if (!showArchived && deepLinkArchiveRetryRef.current !== deepLink.repoId) {
      deepLinkArchiveRetryRef.current = deepLink.repoId
      setShowArchived(true)
      fetchRepos(undefined, true)
    }
  }, [searchParams, repos, showArchived, fetchRepos, handleOpenControlDrawer])

  useEffect(() => {
    if (activeTab === 'links' && activeRepo && isEmbedded) {
      fetchArchElementsForDrawer()
    }
  }, [activeTab, activeRepo, isEmbedded, fetchArchElementsForDrawer])

  const handleGroupSelect = (group: ManagedGroup | null) => {
    const newParams = new URLSearchParams(searchParams)
    if (group) {
      newParams.set('group_id', group.id.toString())
    } else {
      newParams.delete('group_id')
    }
    newParams.set('page', '1')
    setSearchParams(newParams)
  }

  // Branch Audits Fetch
  const fetchBranchAudits = (repoId: number, status = 'all') => {
    setSelectedBranchNames([])
    fetch(`${apiBase}/managed-repos/${repoId}/branches_audit?status=${status}`, {
      headers: { 'Authorization': `Bearer ${token}` }
    })
    .then(res => res.json())
    .then(data => setBranches(Array.isArray(data) ? data : []))
    .catch(err => showToast('error', `获取分支审计列表失败: ${err.message}`))
  }

  const handleTriggerAudit = (repoId: number) => {
    setIsAuditing(true)
    fetch(`${apiBase}/managed-repos/${repoId}/branches_audit/trigger`, {
      method: 'POST',
      headers: { 'Authorization': `Bearer ${token}` }
    })
    .then(res => {
      if (!res.ok) throw new Error('审计分析请求失败')
      return res.json()
    })
    .then(() => {
      showToast('success', '分支活跃度增量分析审计成功！')
      fetchBranchAudits(repoId, branchStatusFilter)
    })
    .catch(err => showToast('error', `启动审计失败: ${err.message}`))
    .finally(() => setIsAuditing(false))
  }

  // Notify Owner to Cleanup
  const handleNotifyOwner = (repoId: number, branchName: string, author: string) => {
    fetch(`${apiBase}/managed-repos/${repoId}/branches_audit/notify`, {
      method: 'POST',
      headers: { 
        'Authorization': `Bearer ${token}`,
        'Content-Type': 'application/json'
      },
      body: JSON.stringify({
        branch_name: branchName,
        owner_name: author
      })
    })
    .then(res => {
      if (!res.ok) throw new Error('发送通知失败')
      return res.json()
    })
    .then(() => {
      showToast('success', `清理通知已成功送达负责人: ${author}`)
    })
    .catch(err => showToast('error', `发送通知失败: ${err.message}`))
  }

  // Cleanup Branches (Physical Delete)
  const handleCleanupBranches = (branchNames: string[]) => {
    if (!activeRepo || branchNames.length === 0) return

    const targetBranches = branches.filter(b => branchNames.includes(b.branch_name))
    const hasUnmerged = targetBranches.some(b => b.status === 'unmerged_stale')

    if (hasUnmerged) {
      const confirmInput = window.prompt(
        `⚠️ 警告：要清理的分支中包含【未合并的僵尸分支】！物理删除会导致未合并的代码提交永久丢失！\n\n请输入 "DELETE" 以确认进行物理删除：\n\n待删除分支:\n${branchNames.slice(0, 5).join('\n')}${branchNames.length > 5 ? '\n...' : ''}`
      )
      if (confirmInput !== 'DELETE') {
        if (confirmInput !== null) {
          showToast('error', '二次确认输入不匹配，已取消物理删除')
        }
        return
      }
    } else {
      const confirmMsg = `确定要在远程平台物理删除以下 ${branchNames.length} 个分支吗？\n\n${branchNames.slice(0, 8).join('\n')}${branchNames.length > 8 ? '\n...' : ''}\n\n注意：物理删除后无法撤销，但代码已安全合入主干。`
      const isConfirmed = window.confirm(confirmMsg)
      if (!isConfirmed) return
    }

    setIsCleaningBranches(true)
    fetch(`${apiBase}/managed-repos/${activeRepo.id}/branches/cleanup`, {
      method: 'POST',
      headers: {
        'Authorization': `Bearer ${token}`,
        'Content-Type': 'application/json'
      },
      body: JSON.stringify({ branch_names: branchNames })
    })
    .then(res => {
      if (!res.ok) return res.json().then(data => { throw new Error(data.error || '物理删除失败') })
      return res.json()
    })
    .then(data => {
      showToast('success', data.message || '物理删除分支成功！')
      setSelectedBranchNames([])
      fetchBranchAudits(activeRepo.id, branchStatusFilter)
      fetchRepos(selectedGroup?.id)
    })
    .catch(err => showToast('error', `物理删除分支失败: ${err.message}`))
    .finally(() => setIsCleaningBranches(false))
  }


  const handleToggleRepoArchive = (repo: ManagedRepository) => {
    fetch(`${apiBase}/managed-repos/${repo.id}/toggle-archive`, {
      method: 'POST',
      headers: { 'Authorization': `Bearer ${token}` }
    })
    .then(res => res.json())
    .then(data => {
      if (data.error) {
        showToast('error', data.error)
      } else {
        showToast('success', repo.is_archived ? '已成功解档代码仓' : '已成功归档代码仓（自动置为非活跃与隐藏）')
        fetchRepos(selectedGroup?.id)
      }
    })
    .catch(err => showToast('error', `更新归档状态失败: ${err.message}`))
  }

  // 单个/批量纳管至 CodeBench
  const handleOnboardRepos = async (repoIds: number[]) => {
    if (repoIds.length === 0) return
    const isSingle = repoIds.length === 1
    if (isSingle) setBusyActionRepoId(repoIds[0])
    else setIsBatchProcessing(true)

    try {
      const res = await fetch(`${apiBase}/managed-repos/onboard-bench`, {
        method: 'POST',
        headers: {
          'Authorization': `Bearer ${token}`,
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({ repo_ids: repoIds }),
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok) {
        throw new Error(data.error || '纳管同步失败')
      }
      if (data.sync_warning) {
        showToast('warning', data.sync_warning)
      } else {
        showToast('success', `已成功将 ${data.onboarded_count || repoIds.length} 个代码仓纳管至 CodeBench`)
      }
      if (!isSingle) setSelectedRepoIds([])
      fetchRepos(selectedGroup?.id)
    } catch (err: any) {
      showToast('error', err?.message || '纳管同步失败')
    } finally {
      if (isSingle) setBusyActionRepoId(null)
      else setIsBatchProcessing(false)
    }
  }

  // 单个/批量取消纳管（软停用 CodeBench 台账）
  const handleOffboardRepos = async (repoIds: number[]) => {
    if (repoIds.length === 0) return
    const linkedModuleCount = repoIds.reduce((sum, id) => {
      return sum + (linkageMap[String(id)]?.arch_modules?.length || 0)
    }, 0)

    const ok = await confirm({
      title: `确定取消纳管选中的 ${repoIds.length} 个代码仓吗？`,
      content: linkedModuleCount > 0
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
      const res = await fetch(`${apiBase}/managed-repos/offboard-bench`, {
        method: 'POST',
        headers: {
          'Authorization': `Bearer ${token}`,
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({ repo_ids: repoIds }),
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok) {
        throw new Error(data.error || '取消纳管失败')
      }
      if (data.sync_warning) {
        showToast('warning', data.sync_warning)
      } else {
        showToast('success', `已取消纳管 ${data.offboarded_count || repoIds.length} 个代码仓`)
      }
      if (!isSingle) setSelectedRepoIds([])
      fetchRepos(selectedGroup?.id)
    } catch (err: any) {
      showToast('error', err?.message || '取消纳管失败')
    } finally {
      if (isSingle) setBusyActionRepoId(null)
      else setIsBatchProcessing(false)
    }
  }

  // 同步失败重试
  const handleRetrySync = async (repoId: number) => {
    setBusyActionRepoId(repoId)
    try {
      const res = await fetch(`${apiBase}/managed-repos/${repoId}/retry-sync`, {
        method: 'POST',
        headers: { 'Authorization': `Bearer ${token}` },
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok) {
        throw new Error(data.error || '重试同步失败')
      }
      showToast('success', '已成功同步至 CodeBench 台账')
      fetchRepos(selectedGroup?.id)
    } catch (err: any) {
      showToast('error', err?.message || '重试同步失败')
      fetchRepos(selectedGroup?.id)
    } finally {
      setBusyActionRepoId(null)
    }
  }

  // 打开单个编辑元数据抽屉
  const openEditDrawer = (repo: ManagedRepository) => {
    const subObj = systemSubsystems.find(s => s.id === repo.subsystem_id)
    const resolvedProdId = repo.subsystem?.parent_id ?? subObj?.parent_id ?? ''
    setEditingRepo(repo)
    setEditProductID(resolvedProdId || '')
    setEditMemberQuery('')
    setEditForm({
      owner_id: repo.owner_id || '',
      department_id: repo.department_id ?? '',
      subsystem_id: repo.subsystem_id ?? '',
      default_branch: repo.default_branch || 'master',
      language: repo.language || 'C',
      machine_types: repo.machine_type
        ? repo.machine_type.split(',').map(s => s.trim()).filter(Boolean)
        : [],
      tags: repo.tags || '',
      related_members: Array.isArray(repo.related_members) ? repo.related_members : [],
      description: repo.description || '',
      sync_to_bench: Boolean(repo.sync_to_bench),
    })
  }

  const handleSaveEditRepo = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!editingRepo) return
    setIsSavingEdit(true)
    try {
      const res = await fetch(`${apiBase}/managed-repos/${editingRepo.id}`, {
        method: 'PATCH',
        headers: {
          'Authorization': `Bearer ${token}`,
          'Content-Type': 'application/json',
        },
        body: JSON.stringify(buildEditRepoPayload(editForm)),
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok) {
        throw new Error(data.error || '保存元数据失败')
      }
      if (data.sync_warning) {
        showToast('warning', `本地已保存，但同步 CodeBench 失败：${data.sync_warning}`)
      } else {
        showToast('success', `代码仓 "${editingRepo.name}" 元数据已更新`)
      }
      setEditingRepo(null)
      fetchRepos(selectedGroup?.id)
    } catch (err: any) {
      showToast('error', err?.message || '保存元数据失败')
    } finally {
      setIsSavingEdit(false)
    }
  }

  const openBatchEditDrawer = () => {
    setBatchProductID('')
    setBatchEditForm({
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
    })
    setShowBatchEditDrawer(true)
  }

  const handleSaveBatchEdit = async (e: React.FormEvent) => {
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
      const res = await fetch(`${apiBase}/managed-repos/batch`, {
        method: 'PATCH',
        headers: {
          'Authorization': `Bearer ${token}`,
          'Content-Type': 'application/json',
        },
        body: JSON.stringify(payload),
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok) {
        throw new Error(data.error || '批量修订失败')
      }
      if (data.sync_warning) {
        showToast('warning', `批量保存成功，但部分推送 CodeBench 失败：${data.sync_warning}`)
      } else {
        showToast('success', `已批量修订 ${selectedRepoIds.length} 个代码仓元数据`)
      }
      setShowBatchEditDrawer(false)
      setSelectedRepoIds([])
      fetchRepos(selectedGroup?.id)
    } catch (err: any) {
      showToast('error', err?.message || '批量修订失败')
    } finally {
      setIsSavingBatchEdit(false)
    }
  }

  // 在抽屉内快捷绑定或新建架构模块到 CodeBench
  const handleQuickBindArchModule = async (e: React.FormEvent, benchRepoId: number) => {
    e.preventDefault()
    setIsBindingArch(true)
    try {
      if (archBindMode === 'existing') {
        if (!archBindTargetId) {
          throw new Error('请选择要绑定的架构功能组或模块')
        }
        const res = await fetch(`/api/arch-elements/${archBindTargetId}`, {
          method: 'PATCH',
          headers: {
            'Authorization': `Bearer ${token}`,
            'Content-Type': 'application/json',
            'X-Portal-Request': 'true',
          },
          body: JSON.stringify({
            repo_id: benchRepoId,
            subdirectory: archBindSubdir.trim(),
            build_dir: archBindBuildDir.trim(),
          }),
        })
        const data = await res.json().catch(() => ({}))
        if (!res.ok) {
          throw new Error(data.error || '绑定架构模块失败')
        }
        showToast('success', '已成功将架构元素绑定至当前代码仓')
        setArchBindTargetId('')
        setArchBindSubdir('')
        setArchBindBuildDir('')
      } else {
        const cleanIdentifier = archNewIdentifier.trim().toUpperCase()
        if (!/^[A-Z0-9_-]+$/.test(cleanIdentifier)) {
          throw new Error('模块标识必须由大写英文字母、数字、下划线或连字符组成')
        }
        if (!archNewParentId || !archNewNameCn.trim() || !archNewNameEn.trim()) {
          throw new Error('请填写父级节点与模块中英文名称')
        }
        const res = await fetch('/api/arch-elements', {
          method: 'POST',
          headers: {
            'Authorization': `Bearer ${token}`,
            'Content-Type': 'application/json',
            'X-Portal-Request': 'true',
          },
          body: JSON.stringify({
            identifier: cleanIdentifier,
            name_cn: archNewNameCn.trim(),
            name_en: archNewNameEn.trim(),
            type: 'module',
            parent_id: Number(archNewParentId),
            repo_id: benchRepoId,
            fd_code: archNewFdCode.trim().toUpperCase(),
            subdirectory: archBindSubdir.trim(),
            build_dir: archBindBuildDir.trim(),
          }),
        })
        const data = await res.json().catch(() => ({}))
        if (!res.ok) {
          throw new Error(data.error || '创建并绑定架构模块失败')
        }
        showToast('success', `已创建模块 "${cleanIdentifier}" 并绑定至当前代码仓`)
        setArchNewIdentifier('')
        setArchNewNameCn('')
        setArchNewNameEn('')
        setArchNewFdCode('')
        setArchBindSubdir('')
        setArchBindBuildDir('')
      }
      fetchLinkageSummary()
      fetchArchElementsForDrawer()
    } catch (err: any) {
      showToast('error', err?.message || '架构绑定操作失败')
    } finally {
      setIsBindingArch(false)
    }
  }

  // Sync Group subgroups & repos from remote CodeHub
  const handleSyncGroup = () => {
    if (!selectedGroup) return

    const confirmSync = window.confirm(
      `确定要同步组 "${selectedGroup.name}" 吗？\n系统将在后台进行递归同步，差量更新所有子组和代码仓，并更新其对应的分支数据。`
    )
    if (!confirmSync) return

    setIsSyncingGroup(true)
    fetch(`${apiBase}/managed-groups/${selectedGroup.id}/sync`, {
      method: 'POST',
      headers: { 'Authorization': `Bearer ${token}` }
    })
    .then(res => {
      if (!res.ok) throw new Error('同步请求失败')
      return res.json()
    })
    .then(data => {
      showToast('success', data.message || '同步任务已成功提交到后台处理队列，系统正在同步中...')
      fetchGroups()
    })
    .catch(err => showToast('error', `同步组失败: ${err.message}`))
    .finally(() => setIsSyncingGroup(false))
  }

  const handleToggleGroupHide = (group: ManagedGroup) => {
    fetch(`${apiBase}/managed-groups/${group.id}/toggle-hide`, {
      method: 'POST',
      headers: { 'Authorization': `Bearer ${token}` }
    })
    .then(res => {
      if (!res.ok) throw new Error('操作失败')
      return res.json()
    })
    .then((data) => {
      const nextHide = !!data.is_hidden
      showToast('success', nextHide ? `已隐藏组 "${group.name}"` : `已取消隐藏组 "${group.name}"`)
      if (selectedGroup?.id === group.id) {
        setSelectedGroup({
          ...selectedGroup,
          is_hidden: nextHide
        })
      }
      setGroups(prev => prev.map(g => g.id === group.id ? { ...g, is_hidden: nextHide } : g))
      fetchGroups()
    })
    .catch(err => showToast('error', `操作失败: ${err.message}`))
  }

  const handleDeleteGroup = (group: ManagedGroup) => {
    if (!window.confirm(`⚠️ 确定要从系统移除根组 "${group.name}" 及其下属的所有子组、代码仓和监控数据吗？此操作无法撤销！`)) {
      return
    }

    fetch(`${apiBase}/managed-groups/${group.id}`, {
      method: 'DELETE',
      headers: { 'Authorization': `Bearer ${token}` }
    })
    .then(res => {
      if (!res.ok) throw new Error('移除根组失败')
      return res.json()
    })
    .then(() => {
      showToast('success', `已成功移除根组 "${group.name}"`)
      if (selectedGroup?.id === group.id) {
        setSelectedGroup(null)
      }
      fetchGroups()
      fetchRepos()
    })
    .catch(err => showToast('error', `移除失败: ${err.message}`))
  }


  // Create Group
  const handleCreateGroup = (e: React.FormEvent) => {
    e.preventDefault()
    if (!newGroupName || !newGroupPath) return

    fetch(`${apiBase}/managed-groups`, {
      method: 'POST',
      headers: {
        'Authorization': `Bearer ${token}`,
        'Content-Type': 'application/json'
      },
      body: JSON.stringify({
        name: newGroupName,
        path: newGroupPath,
        parent_id: null
      })
    })
    .then(async res => {
      if (!res.ok) {
        const errData = await res.json().catch(() => ({}))
        throw new Error(errData.error || '引入组失败')
      }
      return res.json()
    })
    .then(() => {
      showToast('success', `根组 "${newGroupName}" 引入成功！`)
      setShowGroupModal(false)
      setNewGroupName('')
      setNewGroupPath('')
      fetchGroups()
    })
    .catch(err => showToast('error', err.message))
  }

  // Create Repository Approval Request
  const handleCreateRepo = (e: React.FormEvent) => {
    e.preventDefault()
    if (!newRepoName || !newRepoGroup) return

    const payload = {
      type: 'repo_create',
      managed_group_id: newRepoGroup,
      repo_name: newRepoName,
      name: newRepoName,
      owner_id: newRepoOwnerID || undefined,
      department_id: newRepoDepartmentID || undefined,
      subsystem_id: newRepoSubsystemID || undefined,
      language: newRepoLanguage,
      machine_type: newRepoMachineTypes.join(', '),
      tags: newRepoTags,
      description: newRepoDescription,
      default_branch: newRepoDefaultBranch,
      target_branch: newRepoDefaultBranch,
      sync_to_bench: newRepoSyncToBench,
      reason: newRepoDescription || '申请新建被管代码仓'
    }


    // 所有角色（即便是管理员）统一提交审批申请单
    fetch(`${apiBase}/managed-approvals`, {
      method: 'POST',
      headers: {
        'Authorization': `Bearer ${token}`,
        'Content-Type': 'application/json'
      },
      body: JSON.stringify(payload)
    })
    .then(async res => {
      if (!res.ok) {
        const errData = await res.json()
        throw new Error(errData.error || '提交申请单失败')
      }
      return res.json()
    })
    .then(() => {
      showToast('success', `代码仓 "${newRepoName}" 创建申请单已成功提交！等待审批核准。`)
      resetRepoForm()
    })
    .catch(err => showToast('error', err.message))
  }

  // Create Feature Branch
  const handleCreateBranch = (e: React.FormEvent) => {
    e.preventDefault()
    if (!activeRepo || !newBranchName) return

    // 前置命名校验：强制限制以 feature 开头
    if (!newBranchName.startsWith('feature')) {
      setBranchNameError('警告：受保护开发分支必须以 "feature" 前缀开头 (例如 feature-auth 或 feature/auth)')
      return
    }
    setBranchNameError('')
    setIsCreatingBranch(true)

    fetch(`${apiBase}/managed-repos/${activeRepo.id}/branches`, {
      method: 'POST',
      headers: {
        'Authorization': `Bearer ${token}`,
        'Content-Type': 'application/json'
      },
      body: JSON.stringify({
        branch_name: newBranchName,
        source_branch: newBranchSource
      })
    })
    .then(async res => {
      const data = await res.json()
      if (!res.ok) {
        throw new Error(data.error || '分支拉取失败')
      }
      if (data.warning) {
        showToast('warning', `分支已拉取，但分支保护规则自动下发失败: ${data.warning}`)
      } else {
        showToast('success', `分支 "${newBranchName}" 创建并锁定保护规则成功！`)
      }
      setShowBranchModal(false)
      setNewBranchName('')
      fetchBranchAudits(activeRepo.id, branchStatusFilter)
    })
    .catch(err => showToast('error', err.message))
    .finally(() => setIsCreatingBranch(false))
  }

  // Configure ACL
  const handleAddAcl = (e: React.FormEvent) => {
    e.preventDefault()
    if (!newAclPrincipalID || !newAclPrincipalName) return

    fetch(`${apiBase}/managed-acl`, {
      method: 'POST',
      headers: {
        'Authorization': `Bearer ${token}`,
        'Content-Type': 'application/json'
      },
      body: JSON.stringify({
        target_type: aclTargetType,
        target_id: aclTargetID,
        principal_type: newAclPrincipalType,
        principal_id: newAclPrincipalID,
        principal_name: newAclPrincipalName,
        access_level: newAclLevel
      })
    })
    .then(async res => {
      const data = await res.json()
      if (!res.ok) {
        throw new Error(data.error || '授权同步失败')
      }
      showToast('success', `授权成功！已将角色配置下发至 Git 平台。`)
      setShowAddAclModal(false)
      setNewAclPrincipalID(0)
      setNewAclPrincipalName('')
      // 重新加载本地 ACL 缓存以供展示
      fetchAcls(aclTargetType, aclTargetID)
    })
    .catch(err => showToast('error', err.message))
  }

  // Filters group list based on search and sort as a tree DFS
  const filteredGroups = sortGroupsAsTree(
    groups.filter(g => 
      g.name.toLowerCase().includes(groupSearchQuery.toLowerCase()) ||
      g.full_path.toLowerCase().includes(groupSearchQuery.toLowerCase()) ||
      g.id.toString().includes(groupSearchQuery)
    )
  )

  // 统计当前组（含子组）与归档开关范围下的三端联动指标
  const linkageStats = useMemo(
    () => computeManagedRepoLinkageStats(repos, linkageMap),
    [repos, linkageMap],
  )

  // Filters repos list based on search, Product -> Subsystem cascading filters, and top linkage filter
  const filteredRepos = repos.filter(r => {
    if (!matchesLinkageFilter(r, linkageMap[String(r.id)], linkageFilter)) {
      return false
    }
    if (filterSubsystemID) {
      if (String(r.subsystem_id || '') !== filterSubsystemID) return false
    } else if (filterProductID) {
      const subObj = systemSubsystems.find(s => s.id === r.subsystem_id)
      const parentId = r.subsystem?.parent_id ?? subObj?.parent_id
      if (String(parentId || '') !== filterProductID) return false
    }
    if (repoSearchQuery) {
      const q = repoSearchQuery.toLowerCase()
      return r.name.toLowerCase().includes(q) || r.ssh_url.toLowerCase().includes(q)
    }
    return true
  })

  // Sort repos based on sortField
  const sortedRepos = [...filteredRepos].sort((a, b) => {
    if (!sortField) return 0

    if (sortField === 'name') {
      const valA = a.name || ''
      const valB = b.name || ''
      return sortOrder === 'asc' ? valA.localeCompare(valB) : valB.localeCompare(valA)
    }

    if (sortField === 'branch_count') {
      const valA = a.branch_count || 0
      const valB = b.branch_count || 0
      if (valA !== valB) {
        return sortOrder === 'asc' ? valA - valB : valB - valA
      }
      return 0
    }

    if (sortField === 'last_commit_time') {
      const parseTime = (timeStr?: string): number => {
        if (!timeStr || timeStr.startsWith('0001-01-01')) return 0
        const t = Date.parse(timeStr)
        return isNaN(t) ? 0 : t
      }
      const valA = parseTime(a.last_commit_time)
      const valB = parseTime(b.last_commit_time)
      if (valA !== valB) {
        return sortOrder === 'asc' ? valA - valB : valB - valA
      }
      return 0
    }

    return 0
  })

  // Paginate repos
  const totalItems = sortedRepos.length
  const paginatedRepos = sortedRepos.slice((currentPage - 1) * pageSize, currentPage * pageSize)


  const mergedStale = branches.filter(b => b.status === 'merged_stale').length
  const unmergedStale = branches.filter(b => b.status === 'unmerged_stale').length

  return (
    <div className="flex-1 flex-row" style={{ display: 'flex', gap: 24, height: 'calc(100vh - 120px)' }}>

      {/* Group Sidebar */}
      <div className="code-card flex-col" style={{ width: 280, padding: 20, flexShrink: 0 }}>
        <div className="flex-between" style={{ marginBottom: 16 }}>
          <h3 className="text-primary" style={{ fontSize: 16, fontWeight: 700, margin: 0 }}>Groups</h3>
          <div className="flex-center gap-xs">
            <input 
              type="checkbox" 
              id="checkbox-show-hidden" 
              checked={showHidden} 
              onChange={(e) => setShowHidden(e.target.checked)} 
              style={{ cursor: 'pointer', width: 15, height: 15, margin: 0 }}
              title="显示已隐藏嵌套组"
            />
            {isAdmin && (
              <button type="button" onClick={() => setShowGroupModal(true)} className="btn btn-secondary btn-small" style={{ padding: '4px 8px' }} title="引入远程托管平台上的顶层根组">
                <FolderPlus size={14} /> 引入根组
              </button>
            )}
          </div>
        </div>
        
        <div style={{ position: 'relative', marginBottom: 16 }}>
          <Search size={14} className="text-secondary" style={{ position: 'absolute', left: 10, top: 10, pointerEvents: 'none' }} />
          <input 
            type="text" 
            placeholder="搜索组..." 
            value={groupSearchQuery}
            onChange={(e) => setGroupSearchQuery(e.target.value)}
            className="code-input w-full"
            style={{ paddingLeft: 30, fontSize: 13 }}
          />
        </div>

        <div className="flex-1 overflow-y-auto flex-col gap-xs">
          <button 
            type="button"
            onClick={() => handleGroupSelect(null)} 
            className={`btn ${selectedGroup === null ? 'btn-primary' : 'btn-secondary'} w-full flex-center`}
            style={{ justifyContent: 'flex-start', paddingLeft: 12, fontSize: 13, height: 34, gap: 8 }}
          >
            <Folder size={14} /> 
            <span>[全部仓库]</span>
          </button>
          
          {filteredGroups.filter(g => {
            if (!isGroupVisible(g)) return false
            if (!showHidden && (g.is_hidden || isAnyAncestorHidden(g, groups))) {
              return false
            }
            return true
          }).map(g => {
            const isExpanded = !!expandedGroups[g.id]
            const depth = g.full_path.split('/').length - 1
            const hasChildren = groups.some(x => x.parent_id === g.id)
            const isSelfOrParentHidden = g.is_hidden || isAnyAncestorHidden(g, groups)
            const isSelected = selectedGroup?.id === g.id
            return (
              <button 
                type="button"
                key={g.id}
                onClick={() => handleGroupSelect(g)} 
                className={`btn ${isSelected ? 'btn-primary' : 'btn-secondary'} w-full flex-center`}
                style={{ 
                  justifyContent: 'flex-start',
                  paddingLeft: 8 + depth * 14,
                  fontSize: 13,
                  height: 34,
                  gap: 6,
                  opacity: isSelfOrParentHidden ? 0.4 : (g.synced_at ? 1 : 0.65)
                }}
                title={
                  isSelfOrParentHidden 
                    ? '该组（或其父组）已被标记隐藏，默认不参与展示' 
                    : (g.synced_at ? `已同步，最近同步时间: ${new Date(g.synced_at).toLocaleString('zh-CN', { hour12: false })}` : '尚未进行同步，请点击右上角同步按钮进行同步')
                }
              >
                {/* 展开/折叠三角图标 */}
                {hasChildren ? (
                  <span 
                    onClick={(e) => toggleGroupExpand(g.id, e)}
                    className="flex-center cursor-pointer text-muted"
                    style={{ width: 16, height: 16, marginRight: 2 }}
                  >
                    {isExpanded ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                  </span>
                ) : (
                  <span style={{ width: 16, marginRight: 2 }} />
                )}
                
                <Folder size={14} /> 
                <span className="text-truncate flex-1" style={{ textAlign: 'left', textDecoration: isSelfOrParentHidden ? 'line-through' : 'none' }}>
                  {g.name}
                  {isSelfOrParentHidden ? (
                    <span className="text-secondary" style={{ fontSize: 10, marginLeft: 4, fontStyle: 'italic' }}>(已隐藏)</span>
                  ) : (
                    !g.synced_at && <span className="text-secondary" style={{ fontSize: 10, marginLeft: 4, fontStyle: 'italic' }}>(未同步)</span>
                  )}
                </span>
              </button>
            )
          })}
        </div>
      </div>

      {/* Main Panel */}
      <div className="flex-1 flex-col gap-md overflow-hidden">
        
        {/* Statistics & Quick Actions */}
        <div className="code-card flex-between" style={{ padding: 20 }}>
          <div>
            <h2 className="text-primary flex-center" style={{ justifyContent: 'flex-start', fontSize: 20, fontWeight: 700, margin: '0 0 4px 0', gap: 12 }}>
              {selectedGroup ? `当前组：${selectedGroup.full_path}` : '全部辖区被管代码仓'}
              {selectedGroup && (
                <span className={`code-badge ${selectedGroup.synced_at ? 'code-badge--success' : 'code-badge--danger'}`} style={{ borderRadius: 12 }}>
                  {selectedGroup.synced_at ? `已同步 (${new Date(selectedGroup.synced_at).toLocaleString('zh-CN', { hour12: false }).replace(/:\d{2}$/, '')})` : '未同步'}
                </span>
              )}
            </h2>
            <p className="text-secondary" style={{ margin: 0, fontSize: 13 }}>
              所有的代码仓创建与保护分支拉取，均受到统一策略校验和标准化下发。
            </p>
          </div>
          <div className="flex-center gap-sm">
            {isAdmin && selectedGroup && (
              <>
                {!selectedGroup.parent_id ? (
                  <button 
                    onClick={() => handleDeleteGroup(selectedGroup)} 
                    className="btn btn-danger"
                    title="从系统移除根组及其辖下所有同步数据"
                    style={{ padding: '6px 12px' }}
                  >
                    <Trash2 size={15} />
                    移除根组
                  </button>
                ) : (
                  <button 
                    onClick={() => handleToggleGroupHide(selectedGroup)} 
                    className="btn btn-secondary"
                    title={selectedGroup.is_hidden ? '取消屏蔽隐藏，使此组重新在大盘和树节点中展示' : '将该组屏蔽隐藏，默认不参与展示'}
                    style={{ padding: '6px 12px' }}
                  >
                    {selectedGroup.is_hidden ? <Eye size={15} /> : <EyeOff size={15} />}
                    {selectedGroup.is_hidden ? '显示此组' : '隐藏此组'}
                  </button>
                )}
                <button 
                  onClick={handleSyncGroup} 
                  className="btn btn-secondary"
                  style={{ padding: '6px 12px' }}
                  title="同步当前组子树"
                  disabled={isSyncingGroup}
                >
                  <RefreshCw size={15} className={isSyncingGroup ? 'animate-spin' : ''} />
                  同步此组
                </button>
              </>
            )}
            <button onClick={() => {
              if (groups.length === 0) {
                showToast('error', '系统中暂无嵌套组，请先联系管理员创建顶层组！')
                return
              }
              setNewRepoGroup(selectedGroup?.id || groups[0]?.id || 0)
              setShowRepoModal(true)
            }} className="btn btn-primary">
              <Plus size={16} /> 申请新建代码仓
            </button>
          </div>
        </div>

        {/* Repository Table */}
        <div className="code-card flex-1 flex-col overflow-hidden" style={{ padding: 24 }}>
          <div className="flex-between" style={{ marginBottom: 14, gap: 12, flexWrap: 'wrap' }}>
            <h3 className="text-primary" style={{ fontSize: 16, fontWeight: 700, margin: 0 }}>被管仓明细</h3>
            <div className="flex-center gap-md" style={{ flexWrap: 'wrap' }}>
              <select
                value={filterProductID}
                onChange={(e) => {
                  setFilterProductID(e.target.value)
                  setFilterSubsystemID('')
                  setCurrentPage(1)
                }}
                className="code-input"
                style={{ fontSize: 13, minWidth: 150 }}
                aria-label="按产品筛选"
              >
                <option value="">全部产品/系统</option>
                {systemProducts.map(p => (
                  <option key={p.id} value={String(p.id)}>{p.name}</option>
                ))}
              </select>
              <select
                value={filterSubsystemID}
                onChange={(e) => {
                  setFilterSubsystemID(e.target.value)
                  setCurrentPage(1)
                }}
                className="code-input"
                style={{ fontSize: 13, minWidth: 160 }}
                aria-label="按子系统筛选"
              >
                <option value="">全部子系统</option>
                {systemSubsystems
                  .filter(s => !filterProductID || String(s.parent_id ?? '') === filterProductID)
                  .map(s => {
                    const display = (!filterProductID && systemProducts.length > 1 && s.product_name)
                      ? `[${s.product_name}] ${s.name}`
                      : s.name
                    return <option key={s.id} value={String(s.id)}>{display}</option>
                  })}
              </select>
              <label className="flex-center cursor-pointer text-secondary" style={{ gap: 6, fontSize: 13, userSelect: 'none' }}>
                <input 
                  type="checkbox" 
                  checked={showArchived}
                  onChange={(e) => {
                    setShowArchived(e.target.checked)
                    fetchRepos(selectedGroup?.id, e.target.checked)
                  }}
                />
                显示已归档代码仓
              </label>
              <div style={{ position: 'relative', width: 260 }}>
                <Search size={14} className="text-secondary" style={{ position: 'absolute', left: 10, top: 10, pointerEvents: 'none' }} />
                <input 
                  type="text" 
                  placeholder="检索仓库名称或 SSHURL..." 
                  value={repoSearchQuery}
                  onChange={(e) => setRepoSearchQuery(e.target.value)}
                  className="code-input w-full"
                  style={{ paddingLeft: 30, fontSize: 13 }}
                />
              </div>
            </div>
          </div>

          {/* 顶部三端联动 KPI 筛选条 */}
          <div className="code-mrepo-kpi-bar">
            {([
              { key: 'all', label: '全部', count: linkageStats.total, variant: '' },
              { key: 'linked_bench', label: '已纳管 Bench', count: linkageStats.linked_bench, variant: 'success' },
              { key: 'unlinked_bench', label: '未纳管', count: linkageStats.unlinked_bench, variant: '' },
              { key: 'linked_arch', label: '已绑架构', count: linkageStats.linked_arch, variant: 'success' },
              { key: 'unlinked_arch', label: '未关联架构', count: linkageStats.unlinked_arch, variant: '' },
              { key: 'sync_failed', label: '同步失败', count: linkageStats.sync_failed, variant: 'danger' },
              { key: 'archived_warning', label: '归档预警', count: linkageStats.archived_still_active, variant: 'warning' },
            ] as Array<{ key: LinkageFilterKey; label: string; count: number; variant: string }>).map(chip => {
              const isActive = linkageFilter === chip.key
              const variantClass = chip.variant ? ` code-mrepo-kpi-chip--${chip.variant}` : ''
              return (
                <button
                  key={chip.key}
                  type="button"
                  onClick={() => {
                    setLinkageFilter(chip.key)
                    setCurrentPage(1)
                  }}
                  className={`code-mrepo-kpi-chip${variantClass}${isActive ? ' code-mrepo-kpi-chip--active' : ''}`}
                >
                  <span>{chip.label}</span>
                  <span className="code-mrepo-kpi-count">{chip.count}</span>
                </button>
              )
            })}
          </div>

          {/* 批量操作工具条 */}
          {isAdmin && selectedRepoIds.length > 0 && (
            <div className="code-mrepo-batch-bar">
              <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--color-text-primary)' }}>
                已勾选 <span style={{ color: 'var(--color-primary)' }}>{selectedRepoIds.length}</span> 个代码仓
              </div>
              <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
                <button
                  type="button"
                  disabled={isBatchProcessing}
                  onClick={() => handleOnboardRepos(selectedRepoIds)}
                  className="btn btn-primary btn-small"
                >
                  <CheckCircle2 size={13} /> 批量纳管至 Bench
                </button>
                <button
                  type="button"
                  disabled={isBatchProcessing}
                  onClick={() => handleOffboardRepos(selectedRepoIds)}
                  className="btn btn-secondary btn-small"
                >
                  <AlertTriangle size={13} /> 批量取消纳管
                </button>
                <button
                  type="button"
                  disabled={isBatchProcessing}
                  onClick={openBatchEditDrawer}
                  className="btn btn-secondary btn-small"
                >
                  <Edit3 size={13} /> 批量编辑元数据
                </button>
                <button
                  type="button"
                  onClick={() => setSelectedRepoIds([])}
                  className="btn btn-secondary btn-small"
                >
                  清空选择
                </button>
              </div>
            </div>
          )}

          <div className="flex-1 overflow-y-auto">
            <table className="code-table">
              <thead>
                <tr>
                  {isAdmin && (
                    <th style={{ width: 36, textAlign: 'center' }}>
                      <input
                        type="checkbox"
                        checked={
                          paginatedRepos.length > 0 &&
                          paginatedRepos.every(r => selectedRepoIds.includes(r.id))
                        }
                        onChange={(e) => {
                          const pageIds = paginatedRepos.map(r => r.id)
                          if (e.target.checked) {
                            setSelectedRepoIds(prev => Array.from(new Set([...prev, ...pageIds])).slice(0, 200))
                          } else {
                            setSelectedRepoIds(prev => prev.filter(id => !pageIds.includes(id)))
                          }
                        }}
                        aria-label="全选当前页"
                      />
                    </th>
                  )}
                  <th style={{ width: 70 }}>仓库 ID</th>
                  <th 
                    onClick={() => handleSort('name')} 
                    className="cursor-pointer"
                    title="点击按仓库名称排序"
                  >
                    仓库名称 {sortField === 'name' ? (sortOrder === 'asc' ? '↑' : '↓') : '↕'}
                  </th>
                  <th>所属嵌套组</th>
                  <th>Bench 纳管态</th>
                  <th>架构关联</th>
                  <th 
                    onClick={() => handleSort('branch_count')} 
                    className="cursor-pointer"
                    title="点击按分支总数排序"
                  >
                    分支数 (活/僵/已合并) {sortField === 'branch_count' ? (sortOrder === 'asc' ? '↑' : '↓') : '↕'}
                  </th>
                  <th 
                    onClick={() => handleSort('last_commit_time')} 
                    className="cursor-pointer"
                    title="点击按最新提交时间排序"
                  >
                    最新提交时间 {sortField === 'last_commit_time' ? (sortOrder === 'asc' ? '↑' : '↓') : '↕'}
                  </th>
                  <th style={{ textAlign: 'right' }}>操作</th>
                </tr>
              </thead>
              <tbody>
                {paginatedRepos.length === 0 ? (
                  <EmptyState
                    inTable
                    colSpan={isAdmin ? 9 : 8}
                    icon={<AlertCircle size={32} />}
                    title="未发现符合条件的被管代码仓"
                    description="您可以尝试切换搜索词或调整左侧分组"
                  />
                ) : (
                  paginatedRepos.map(r => {
                    const linkage = linkageMap[String(r.id)]
                    const benchRepo = linkage?.bench_repo || null
                    const archModules = linkage?.arch_modules || []
                    const isChecked = selectedRepoIds.includes(r.id)
                    const isRowBusy = busyActionRepoId === r.id
                    return (
                    <tr key={r.id} style={{ opacity: r.is_archived ? 0.65 : 1 }}>
                      {isAdmin && (
                        <td style={{ textAlign: 'center' }}>
                          <input
                            type="checkbox"
                            checked={isChecked}
                            onChange={(e) => {
                              if (e.target.checked) {
                                setSelectedRepoIds(prev => (prev.includes(r.id) ? prev : [...prev, r.id].slice(0, 200)))
                              } else {
                                setSelectedRepoIds(prev => prev.filter(id => id !== r.id))
                              }
                            }}
                            aria-label={`选择仓库 ${r.name}`}
                          />
                        </td>
                      )}
                      <td className="text-secondary">{r.id}</td>
                      <td style={{ padding: '14px 8px', fontWeight: 600 }}>
                        <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                          <div style={{ display: 'inline-flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                            {r.http_url ? (
                              <a
                                href={r.http_url}
                                target="_blank"
                                rel="noopener noreferrer"
                                style={{
                                  color: 'var(--text-main)',
                                  textDecoration: 'none',
                                  display: 'inline-flex',
                                  alignItems: 'center',
                                  gap: 4,
                                  transition: 'color 0.15s ease'
                                }}
                                onMouseEnter={(e) => (e.currentTarget.style.color = '#6366f1')}
                                onMouseLeave={(e) => (e.currentTarget.style.color = 'var(--text-main)')}
                                title={`点击在浏览器中打开代码仓: ${r.http_url}`}
                              >
                                <span>{r.name}</span>
                                <ExternalLink size={13} style={{ opacity: 0.6 }} />
                              </a>
                            ) : (
                              <span>{r.name}</span>
                            )}
                            {r.is_archived && (
                              <span className="badge" style={{ padding: '1px 6px', borderRadius: 4, background: 'rgba(148, 163, 184, 0.2)', color: '#94a3b8', fontSize: 11, fontWeight: 500 }}>
                                已归档
                              </span>
                            )}
                            {r.language && (
                              <span className="badge" style={{ padding: '1px 6px', borderRadius: 4, background: 'rgba(59, 130, 246, 0.12)', color: '#60a5fa', fontSize: 11, fontWeight: 500 }}>
                                {r.language}
                              </span>
                            )}
                            {r.machine_type && r.machine_type.split(',').map((item, idx) => {
                              const trimmed = item.trim()
                              if (!trimmed) return null
                              const labelMap: Record<string, string> = { SCH: '上位机', LCH: '下位机', DHH: '数据机', OTHER: '其它' }
                              return (
                                <span key={idx} className="badge" style={{ padding: '1px 6px', borderRadius: 4, background: 'rgba(168, 85, 247, 0.12)', color: '#c084fc', fontSize: 11, fontWeight: 500 }}>
                                  {labelMap[trimmed] || trimmed}
                                </span>
                              )
                            })}
                          </div>
                          {(r.owner || r.subsystem || r.department) && (
                            <div style={{ fontSize: 11, color: 'var(--text-secondary)', display: 'flex', gap: 10, alignItems: 'center', flexWrap: 'wrap' }}>
                              {r.owner && <span>责任人: {r.owner.name || r.owner.username}</span>}
                              {r.subsystem && (
                                <span>
                                  子系统: {r.subsystem.parent?.name ? `${r.subsystem.parent.name} / ${r.subsystem.name}` : r.subsystem.name}
                                </span>
                              )}
                              {r.department && (() => {
                                const fullPath = getDepartmentDisplayPath(r.department)
                                return <span title={fullPath}>部门: {getShortDepartmentPath(fullPath, 2)}</span>
                              })()}
                            </div>
                          )}
                        </div>
                      </td>
                      <td style={{ padding: '14px 8px' }}>
                        <span className="badge badge-secondary" style={{ background: 'rgba(129, 138, 248, 0.1)', color: '#818cf8' }}>
                          {r.group?.full_path || 'Default'}
                        </span>
                      </td>
                      <td style={{ padding: '14px 8px' }}>
                        <div className="code-mrepo-cell-stack">
                          {r.bench_sync_status === 'failed' ? (
                            <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                              <span
                                className="code-mrepo-pill code-mrepo-pill--danger"
                                title={r.bench_sync_error || '推送至 CodeBench 失败'}
                              >
                                <AlertTriangle size={11} /> 同步失败
                              </span>
                              {isAdmin && (
                                <button
                                  type="button"
                                  disabled={isRowBusy}
                                  onClick={() => handleRetrySync(r.id)}
                                  className="code-mrepo-inline-action"
                                >
                                  <RotateCcw size={11} /> 重试
                                </button>
                              )}
                            </div>
                          ) : benchRepo ? (
                            <>
                              <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                                {isEmbedded ? (
                                  <button
                                    type="button"
                                    onClick={() => navigate(`/admin/teams/repositories?repo_id=${benchRepo.id}`)}
                                    className="code-mrepo-pill code-mrepo-pill--success"
                                    style={{ cursor: 'pointer' }}
                                    title={`在 CodeBench 代码仓台账中查看 #${benchRepo.id}`}
                                  >
                                    <CheckCircle2 size={11} /> 已纳管 ↗
                                  </button>
                                ) : (
                                  <span className="code-mrepo-pill code-mrepo-pill--success">
                                    <CheckCircle2 size={11} /> 已纳管
                                  </span>
                                )}
                                {!benchRepo.is_active && (
                                  <span className="code-mrepo-pill code-mrepo-pill--muted">台账已停用</span>
                                )}
                              </div>
                              {linkage?.metadata_drift && (
                                <div style={{ display: 'flex', alignItems: 'center', gap: 4 }}>
                                  <span className="code-mrepo-pill code-mrepo-pill--warning" title="上游元数据与 CodeBench 台账存在差异">
                                    元数据漂移
                                  </span>
                                  {isAdmin && (
                                    <button
                                      type="button"
                                      disabled={isRowBusy}
                                      onClick={() => handleRetrySync(r.id)}
                                      className="code-mrepo-inline-action"
                                      title="重新对齐至 CodeBench"
                                    >
                                      同步
                                    </button>
                                  )}
                                </div>
                              )}
                              {r.is_archived && benchRepo.is_active && (
                                <span className="code-mrepo-pill code-mrepo-pill--warning" title="托管平台已归档，但 CodeBench 仍处于活跃状态">
                                  归档仍活跃
                                </span>
                              )}
                            </>
                          ) : r.sync_to_bench ? (
                            <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                              <span className="code-mrepo-pill code-mrepo-pill--warning">待同步</span>
                              {isAdmin && (
                                <button
                                  type="button"
                                  disabled={isRowBusy}
                                  onClick={() => handleRetrySync(r.id)}
                                  className="code-mrepo-inline-action"
                                >
                                  <RotateCcw size={11} /> 同步
                                </button>
                              )}
                            </div>
                          ) : (
                            <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                              <span className="code-mrepo-pill code-mrepo-pill--muted">未纳管</span>
                              {isAdmin && (
                                <button
                                  type="button"
                                  disabled={isRowBusy}
                                  onClick={() => handleOnboardRepos([r.id])}
                                  className="code-mrepo-inline-action"
                                >
                                  纳管
                                </button>
                              )}
                            </div>
                          )}
                        </div>
                      </td>
                      <td style={{ padding: '14px 8px' }}>
                        <div className="code-mrepo-cell-stack">
                          {archModules.length > 0 ? (
                            <button
                              type="button"
                              onClick={() => handleOpenControlDrawer(r, 'links')}
                              className="code-mrepo-pill code-mrepo-pill--primary"
                              style={{ cursor: 'pointer' }}
                              title={archModules.map(m => m.full_path).join('\n')}
                            >
                              <Layers size={11} /> 已绑 {archModules.length} 模块
                            </button>
                          ) : (
                            <button
                              type="button"
                              onClick={() => handleOpenControlDrawer(r, 'links')}
                              className="code-mrepo-pill code-mrepo-pill--muted"
                              style={{ cursor: 'pointer' }}
                              title="点击查看台账与绑定架构模块"
                            >
                              未绑模块
                            </button>
                          )}
                        </div>
                      </td>
                      <td style={{ padding: '14px 8px' }}>
                        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                          <span className="badge badge-secondary" title="分支总数" style={{ padding: '2px 6px', borderRadius: 4, background: 'rgba(255, 255, 255, 0.08)', color: 'var(--text-main)', fontWeight: 600 }}>
                            共 {r.branch_count || 0}
                          </span>
                          {(r.branch_count || 0) > 0 && (
                            <>
                              <span className="badge" title="活跃分支" style={{ padding: '2px 6px', borderRadius: 4, background: 'rgba(16, 185, 129, 0.1)', color: '#10b981', fontSize: 11 }}>
                                活 {r.active_count || 0}
                              </span>
                              <span className="badge" title="未合并僵尸" style={{ padding: '2px 6px', borderRadius: 4, background: 'rgba(239, 68, 68, 0.1)', color: '#ef4444', fontSize: 11 }}>
                                僵 {r.stale_unmerged_count || 0}
                              </span>
                              <span className="badge" title="已合并待清理" style={{ padding: '2px 6px', borderRadius: 4, background: 'rgba(245, 158, 11, 0.1)', color: '#f59e0b', fontSize: 11 }}>
                                合 {r.stale_merged_count || 0}
                              </span>
                            </>
                          )}
                        </div>
                      </td>
                      <td style={{ padding: '14px 8px', color: 'var(--text-secondary)' }}>
                        {formatLastCommitTime(r.last_commit_time)}
                      </td>

                      <td style={{ padding: '14px 8px', textAlign: 'right' }}>
                        <div style={{ display: 'inline-flex', gap: 8 }}>
                          <button onClick={() => handleOpenControlDrawer(r, 'branches')} className="btn btn-secondary btn-small" title="查看仓库管控大盘、分支审计与台账架构">
                            <GitBranch size={13} /> 管控
                          </button>
                          {isAdmin && (
                            <button
                              type="button"
                              onClick={() => openEditDrawer(r)}
                              className="btn btn-secondary btn-small"
                              title="编辑仓库元数据（单向同步至 CodeBench）"
                            >
                              <Edit3 size={13} /> 编辑
                            </button>
                          )}
                          <button 
                            disabled={isAuditing || r.is_archived}
                            onClick={() => handleTriggerAudit(r.id)} 
                            className="btn btn-secondary btn-small"
                            title={r.is_archived ? '已归档仓库无法审计分析' : '手动即时触发该代码仓的分支审计分析'}
                          >
                            <RefreshCw size={13} className={isAuditing ? 'animate-spin' : ''} />
                          </button>
                          {isAdmin && (
                            <button
                              onClick={() => handleToggleRepoArchive(r)}
                              className="btn btn-secondary btn-small"
                              title={r.is_archived ? '解除归档，恢复活跃管控' : '将代码仓归档（自动置为非活跃与隐藏）'}
                              style={{ color: r.is_archived ? '#10b981' : '#64748b' }}
                            >
                              <Archive size={13} /> {r.is_archived ? '解档' : '归档'}
                            </button>
                          )}
                        </div>
                      </td>

                    </tr>
                  )})
                )}
              </tbody>
            </table>
          </div>

          {/* Pagination Footer */}
          {totalItems > 0 && (
            <div style={{ marginTop: 16 }}>
              <Pagination totalItems={totalItems} defaultPageSize={15} />
            </div>
          )}
        </div>
      </div>

      {/* Branch Audit & ACL Sidebar Modal/Drawer */}
      <Drawer
        open={!!activeRepo}
        onClose={handleCloseControlDrawer}
        width="min(1040px, 94vw)"
        showCloseButton={false}
        bodyStyle={{ padding: 32, gap: 24, display: 'flex', flexDirection: 'column' }}
      >
        {activeRepo && (
          <>
            {/* Header */}
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
              <div>
                <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  <span className="badge badge-secondary" style={{ fontSize: 11 }}>Project ID: {activeRepo.id}</span>
                  <span style={{ fontSize: 13, color: 'var(--text-secondary)' }}>{activeRepo.group?.full_path}</span>
                </div>
                <h2 style={{ fontSize: 22, fontWeight: 700, margin: '6px 0 0 0', display: 'flex', alignItems: 'center', gap: 8 }}>
                  仓库管控大盘: {activeRepo.http_url ? (
                    <a
                      href={activeRepo.http_url}
                      target="_blank"
                      rel="noopener noreferrer"
                      style={{
                        color: 'var(--text-main)',
                        textDecoration: 'none',
                        display: 'inline-flex',
                        alignItems: 'center',
                        gap: 6,
                        transition: 'color 0.15s ease'
                      }}
                      onMouseEnter={(e) => (e.currentTarget.style.color = '#6366f1')}
                      onMouseLeave={(e) => (e.currentTarget.style.color = 'var(--text-main)')}
                      title={`点击在浏览器中打开代码仓: ${activeRepo.http_url}`}
                    >
                      <span>{activeRepo.name}</span>
                      <ExternalLink size={16} style={{ opacity: 0.7 }} />
                    </a>
                  ) : activeRepo.name}
                </h2>
              </div>
              <button 
                type="button"
                onClick={handleCloseControlDrawer} 
                className="btn btn-secondary btn-small" 
                style={{ padding: '6px', borderRadius: '50%', display: 'inline-flex', alignItems: 'center', justifyContent: 'center' }}
                title="关闭管控大盘 (或点击背景区域)"
              >
                <X size={16} />
              </button>
            </div>

            {/* Stale branch summaries */}
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, 1fr)', gap: 16 }}>
              <div className="glass-card" style={{ padding: '14px 20px', borderLeft: '4px solid #ef4444' }}>
                <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>未合并僵尸分支</div>
                <div style={{ fontSize: 24, fontWeight: 700, marginTop: 4 }}>{unmergedStale} 个</div>
              </div>
              <div className="glass-card" style={{ padding: '14px 20px', borderLeft: '4px solid #f59e0b' }}>
                <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>已合并待清理</div>
                <div style={{ fontSize: 24, fontWeight: 700, marginTop: 4 }}>{mergedStale} 个</div>
              </div>
              <div className="glass-card" style={{ padding: '14px 20px', borderLeft: '4px solid #10b981' }}>
                <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>分支总存量</div>
                <div style={{ fontSize: 24, fontWeight: 700, marginTop: 4 }}>{branches.length} 个</div>
              </div>
            </div>

            {/* Tabs */}
            <div style={{ display: 'flex', gap: 12, borderBottom: '1px solid var(--border-color)', paddingBottom: 8 }}>
              <button 
                onClick={() => setActiveTab('branches')}
                style={{
                  padding: '6px 14px',
                  borderRadius: 6,
                  border: '1px solid',
                  borderColor: activeTab === 'branches' ? 'var(--border-color)' : 'transparent',
                  background: activeTab === 'branches' ? 'var(--bg-primary)' : 'transparent',
                  color: activeTab === 'branches' ? 'var(--text-main)' : 'var(--text-secondary)',
                  fontWeight: activeTab === 'branches' ? 600 : 400,
                  cursor: 'pointer',
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 6,
                  fontSize: 13
                }}
              >
                <GitBranch size={14} /> 分支审计 (Audits)
              </button>
              <button 
                type="button"
                onClick={() => setActiveTab('acl')}
                style={{
                  padding: '6px 14px',
                  borderRadius: 6,
                  border: '1px solid',
                  borderColor: activeTab === 'acl' ? 'var(--border-color)' : 'transparent',
                  background: activeTab === 'acl' ? 'var(--bg-primary)' : 'transparent',
                  color: activeTab === 'acl' ? 'var(--text-main)' : 'var(--text-secondary)',
                  fontWeight: activeTab === 'acl' ? 600 : 400,
                  cursor: 'pointer',
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 6,
                  fontSize: 13
                }}
              >
                <Users size={14} /> 权限同步 (ACLs)
              </button>
              <button 
                type="button"
                onClick={() => setActiveTab('links')}
                style={{
                  padding: '6px 14px',
                  borderRadius: 6,
                  border: '1px solid',
                  borderColor: activeTab === 'links' ? 'var(--border-color)' : 'transparent',
                  background: activeTab === 'links' ? 'var(--bg-primary)' : 'transparent',
                  color: activeTab === 'links' ? 'var(--text-main)' : 'var(--text-secondary)',
                  fontWeight: activeTab === 'links' ? 600 : 400,
                  cursor: 'pointer',
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 6,
                  fontSize: 13
                }}
              >
                <Link2 size={14} /> 台账与架构 ({linkageMap[String(activeRepo.id)]?.arch_modules?.length || 0})
              </button>
            </div>

            {/* TAB 1: Branch Auditing */}
            {activeTab === 'branches' && (() => {
              const selectableBranches = branches.filter(b => b.status !== 'active')
              const allSelectableNames = selectableBranches.map(b => b.branch_name)
              const isAllSelected = allSelectableNames.length > 0 && allSelectableNames.every(name => selectedBranchNames.includes(name))
              
              const mergedStaleBranches = branches.filter(b => b.status === 'merged_stale')
              const unmergedStaleBranches = branches.filter(b => b.status === 'unmerged_stale')
              const activeBranches = branches.filter(b => b.status === 'active')

              const handleToggleSelectAll = () => {
                if (isAllSelected) {
                  setSelectedBranchNames([])
                } else {
                  setSelectedBranchNames(allSelectableNames)
                }
              }

              const handleToggleSelectBranch = (branchName: string) => {
                setSelectedBranchNames(prev => 
                  prev.includes(branchName) 
                    ? prev.filter(name => name !== branchName)
                    : [...prev, branchName]
                )
              }

              return (
                <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: 16, overflow: 'hidden' }}>
                  {/* Visual Stats Overview Cards */}
                  <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, 1fr)', gap: 12 }}>
                    <div style={{ background: 'var(--bg-primary)', padding: '10px 14px', borderRadius: 6, border: '1px solid var(--border-color)', display: 'flex', flexDirection: 'column', gap: 4 }}>
                      <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>已合并待清理 (Merged)</span>
                      <div style={{ display: 'flex', alignItems: 'baseline', gap: 6 }}>
                        <span style={{ fontSize: 20, fontWeight: 700, color: '#f59e0b' }}>{mergedStaleBranches.length}</span>
                        <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>个分支</span>
                      </div>
                    </div>
                    <div style={{ background: 'var(--bg-primary)', padding: '10px 14px', borderRadius: 6, border: '1px solid var(--border-color)', display: 'flex', flexDirection: 'column', gap: 4 }}>
                      <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>未合并僵尸 (Zombie)</span>
                      <div style={{ display: 'flex', alignItems: 'baseline', gap: 6 }}>
                        <span style={{ fontSize: 20, fontWeight: 700, color: '#ef4444' }}>{unmergedStaleBranches.length}</span>
                        <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>个分支</span>
                      </div>
                    </div>
                    <div style={{ background: 'var(--bg-primary)', padding: '10px 14px', borderRadius: 6, border: '1px solid var(--border-color)', display: 'flex', flexDirection: 'column', gap: 4 }}>
                      <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>安全活跃分支 (Active)</span>
                      <div style={{ display: 'flex', alignItems: 'baseline', gap: 6 }}>
                        <span style={{ fontSize: 20, fontWeight: 700, color: '#10b981' }}>{activeBranches.length}</span>
                        <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>个分支</span>
                      </div>
                    </div>
                  </div>

                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                    <div style={{ display: 'flex', gap: 10, alignItems: 'center' }}>
                      <span style={{ fontSize: 13, fontWeight: 600 }}>分支状态过滤:</span>
                      <select 
                        value={branchStatusFilter} 
                        onChange={(e) => {
                          setBranchStatusFilter(e.target.value)
                          fetchBranchAudits(activeRepo.id, e.target.value)
                        }}
                        style={{ background: 'var(--bg-primary)', border: '1px solid var(--border-color)', color: 'var(--text-main)', borderRadius: 4, padding: '4px 8px', fontSize: 13 }}
                      >
                        <option value="all">[全部存量分支]</option>
                        <option value="active">🟢 活跃分支 (Active)</option>
                        <option value="merged_stale">🟡 已合并待清理 (Merged)</option>
                        <option value="unmerged_stale">🔴 未合并僵尸 (Zombie)</option>
                      </select>
                    </div>

                    <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                      {/* Quick One-Click Clean for Merged Branches */}
                      <button 
                        disabled={isCleaningBranches || mergedStaleBranches.length === 0} 
                        onClick={() => handleCleanupBranches(mergedStaleBranches.map(b => b.branch_name))}
                        style={{
                          background: mergedStaleBranches.length > 0 ? 'rgba(245, 158, 11, 0.12)' : 'var(--bg-primary)',
                          color: mergedStaleBranches.length > 0 ? '#d97706' : 'var(--text-secondary)',
                          border: mergedStaleBranches.length > 0 ? '1px solid rgba(245, 158, 11, 0.3)' : '1px solid var(--border-color)',
                          padding: '5px 10px', fontSize: 12, borderRadius: 4, cursor: 'pointer', display: 'inline-flex', alignItems: 'center', gap: 4
                        }}
                        title="一键物理删除所有已合入 master 的安全分支"
                      >
                        <Zap size={13} /> 
                        一键清理 ({mergedStaleBranches.length})
                      </button>

                      {/* Batch Physical Delete */}
                      <button 
                        disabled={isCleaningBranches || selectedBranchNames.length === 0} 
                        onClick={() => handleCleanupBranches(selectedBranchNames)}
                        style={{
                          background: selectedBranchNames.length > 0 ? 'rgba(239, 68, 68, 0.12)' : 'var(--bg-primary)',
                          color: selectedBranchNames.length > 0 ? '#dc2626' : 'var(--text-secondary)',
                          border: selectedBranchNames.length > 0 ? '1px solid rgba(239, 68, 68, 0.3)' : '1px solid var(--border-color)',
                          padding: '5px 10px', fontSize: 12, borderRadius: 4, cursor: 'pointer', display: 'inline-flex', alignItems: 'center', gap: 4
                        }}
                        title="批量物理删除已选中的非活动分支"
                      >
                        <Trash2 size={13} /> 
                        批量删除 ({selectedBranchNames.length})
                      </button>

                      <button onClick={() => setShowBranchModal(true)} className="btn btn-secondary btn-small" title="新建保护 feature 分支">
                        <Plus size={13} /> 新建分支
                      </button>
                      <button 
                        disabled={isAuditing} 
                        onClick={() => handleTriggerAudit(activeRepo.id)} 
                        className="btn btn-secondary btn-small"
                        title="手动即时触发该代码仓的分支审计分析"
                      >
                        <RefreshCw size={13} className={isAuditing ? 'animate-spin' : ''} /> 审计
                      </button>
                    </div>
                  </div>

                  {/* Table list */}
                  <div style={{ flex: 1, overflowY: 'auto' }}>
                    <table className="table" style={{ width: '100%', borderCollapse: 'collapse' }}>
                      <thead>
                        <tr style={{ textAlign: 'left', borderBottom: '1px solid var(--border-color)', color: 'var(--text-secondary)', fontSize: 12 }}>
                          <th style={{ padding: '8px 4px', width: 32, textAlign: 'center' }}>
                            <input 
                              type="checkbox" 
                              checked={isAllSelected} 
                              disabled={allSelectableNames.length === 0}
                              onChange={handleToggleSelectAll}
                            />
                          </th>
                          <th style={{ padding: '8px 4px' }}>分支名称</th>
                          <th style={{ padding: '8px 4px' }}>最后提交人</th>
                          <th style={{ padding: '8px 4px' }}>更新时间</th>
                          <th style={{ padding: '8px 4px' }}>状态</th>
                          <th style={{ padding: '8px 4px', textAlign: 'right' }}>建议操作</th>
                        </tr>
                      </thead>
                      <tbody>
                        {branches.length === 0 ? (
                          <tr>
                            <td colSpan={6} style={{ textAlign: 'center', padding: 24, color: 'var(--text-secondary)', fontSize: 13 }}>
                              无匹配的分支审计结果。
                            </td>
                          </tr>
                        ) : (
                          branches.map(b => (
                            <tr key={b.id} style={{ borderBottom: '1px solid var(--border-color)', fontSize: 12 }}>
                              <td style={{ padding: '10px 4px', textAlign: 'center' }}>
                                {b.status !== 'active' ? (
                                  <input 
                                    type="checkbox" 
                                    checked={selectedBranchNames.includes(b.branch_name)} 
                                    onChange={() => handleToggleSelectBranch(b.branch_name)}
                                  />
                                ) : null}
                              </td>
                              <td style={{ padding: '10px 4px', fontFamily: 'monospace', fontWeight: 600 }}>{b.branch_name}</td>
                              <td style={{ padding: '10px 4px' }}>{b.last_author || 'unknown'}</td>
                              <td style={{ padding: '10px 4px', color: 'var(--text-secondary)' }}>
                                {new Date(b.last_commit_time).toLocaleDateString()}
                              </td>
                              <td style={{ padding: '10px 4px' }}>
                                {b.status === 'active' && <span style={{ color: '#10b981' }}>🟢 Active</span>}
                                {b.status === 'merged_stale' && <span style={{ color: '#f59e0b', fontWeight: 600 }}>🟡 已合并待删</span>}
                                {b.status === 'unmerged_stale' && <span style={{ color: '#ef4444', fontWeight: 600 }}>🔴 僵尸分支</span>}
                              </td>
                              <td style={{ padding: '10px 4px', textAlign: 'right' }}>
                                {b.status !== 'active' ? (
                                  <div style={{ display: 'inline-flex', gap: 6 }}>
                                    <button 
                                      onClick={() => handleNotifyOwner(activeRepo.id, b.branch_name, b.last_author)}
                                      className="btn btn-secondary btn-small" 
                                      style={{ padding: '2px 6px', fontSize: 11 }}
                                      title="提醒分支负责人清理"
                                    >
                                      <Send size={10} />
                                    </button>
                                    <button 
                                      onClick={() => handleCleanupBranches([b.branch_name])}
                                      disabled={isCleaningBranches}
                                      className="btn btn-secondary btn-small" 
                                      style={{ padding: '2px 6px', fontSize: 11, color: '#ef4444', borderColor: 'var(--border-color)' }}
                                      title="在远程 Git 平台物理删除该分支"
                                    >
                                      <Trash2 size={10} />
                                    </button>
                                  </div>
                                ) : (
                                  <span style={{ color: 'var(--text-secondary)', fontSize: 11 }}>已安全保护</span>
                                )}
                              </td>
                            </tr>
                          ))
                        )}
                      </tbody>
                    </table>
                  </div>
                  <div style={{ fontSize: 11, color: 'var(--text-secondary)', background: 'var(--bg-primary)', padding: 12, borderRadius: 6, border: '1px solid var(--border-color)' }}>
                    💡 <b>安全清理原则说明：</b>系统支持【一键清理已合并分支】与在线【批量物理删除】。未合并的僵尸分支强行物理删除时须输入 <code>DELETE</code> 二次确认。删除后会自动同步清空远程 Git 平台及本地审计数据。
                  </div>
                </div>
              )
            })()}

            {/* TAB 2: ACL Configuration Cache */}
            {activeTab === 'acl' && (
              <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: 16, overflow: 'hidden' }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span style={{ fontSize: 13, color: 'var(--text-secondary)' }}>
                    以下记录了本系统成功配置并下发至 Git 托管平台的成员与群组授权明细：
                  </span>
                  <button onClick={() => setShowAddAclModal(true)} className="btn btn-secondary btn-small" title="添加成员/群组授权记录">
                    <Plus size={13} /> 添加授权
                  </button>
                </div>

                <div style={{ flex: 1, overflowY: 'auto' }}>
                  <table className="table" style={{ width: '100%', borderCollapse: 'collapse' }}>
                    <thead>
                      <tr style={{ textAlign: 'left', borderBottom: '1px solid var(--border-color)', color: 'var(--text-secondary)', fontSize: 12 }}>
                        <th style={{ padding: '8px 4px' }}>主体类型</th>
                        <th style={{ padding: '8px 4px' }}>成员/群组名称</th>
                        <th style={{ padding: '8px 4px' }}>本地角色/权限</th>
                        <th style={{ padding: '8px 4px' }}>同步状态</th>
                        <th style={{ padding: '8px 4px' }}>最后变更时间</th>
                      </tr>
                    </thead>
                    <tbody>
                      {acls.map(a => (
                        <tr key={a.id} style={{ borderBottom: '1px solid var(--border-color)', fontSize: 12 }}>
                          <td style={{ padding: '10px 4px' }}>
                            <span className="badge badge-secondary" style={{ fontSize: 10 }}>
                              {a.principal_type === 'user' ? '👤 个人' : '👥 用户组'}
                            </span>
                          </td>
                          <td style={{ padding: '10px 4px', fontWeight: 600 }}>{a.principal_name}</td>
                          <td style={{ padding: '10px 4px' }}>
                            {a.access_level === 50 ? '👑 Owner' : a.access_level === 30 ? '🛠️ Developer' : '📖 Reporter'}
                          </td>
                          <td style={{ padding: '10px 4px' }}>
                            <span style={{ color: '#10b981', fontWeight: 600 }}>🟢 已同步</span>
                          </td>
                          <td style={{ padding: '10px 4px', color: 'var(--text-secondary)' }}>{a.updated_at}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            )}

            {/* TAB 3: CodeBench 台账与架构关联 */}
            {activeTab === 'links' && (() => {
              const linkage = linkageMap[String(activeRepo.id)]
              const benchRepo = linkage?.bench_repo || null
              const archModules = linkage?.arch_modules || []
              const bindableArchNodes = archElements.filter(el => el.type === 'group' || el.type === 'module')
              const parentCandidates = archElements.filter(el => el.type === 'subsystem' || el.type === 'group')

              return (
                <div style={{ flex: 1, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 16 }}>
                  {/* 区块 A：CodeBench 纳管状态与操作 */}
                  <div className="code-mrepo-drawer-card">
                    <div className="code-mrepo-drawer-card-header">
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                        <strong style={{ fontSize: 14, color: 'var(--color-text-primary)' }}>CodeBench 共享台账</strong>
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
                      <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
                        {isEmbedded && benchRepo && (
                          <button
                            type="button"
                            onClick={() => navigate(`/admin/teams/repositories?repo_id=${benchRepo.id}`)}
                            className="btn btn-primary btn-small"
                          >
                            在 CodeBench 台账查看 <ExternalLink size={12} />
                          </button>
                        )}
                        {isAdmin && (
                          <button
                            type="button"
                            onClick={() => openEditDrawer(activeRepo)}
                            className="btn btn-secondary btn-small"
                          >
                            <Edit3 size={12} /> 编辑元数据
                          </button>
                        )}
                        {isAdmin && (!benchRepo || activeRepo.bench_sync_status === 'failed' || linkage?.metadata_drift) && (
                          <button
                            type="button"
                            disabled={busyActionRepoId === activeRepo.id}
                            onClick={() => activeRepo.sync_to_bench ? handleRetrySync(activeRepo.id) : handleOnboardRepos([activeRepo.id])}
                            className="btn btn-secondary btn-small"
                          >
                            <RotateCcw size={12} /> {activeRepo.sync_to_bench ? '重试同步' : '立即纳管'}
                          </button>
                        )}
                        {isAdmin && activeRepo.sync_to_bench && (
                          <button
                            type="button"
                            disabled={busyActionRepoId === activeRepo.id}
                            onClick={() => handleOffboardRepos([activeRepo.id])}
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
                        <span className="code-mrepo-meta-value">{activeRepo.sync_to_bench ? '已开启' : '未开启'}</span>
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

                    {activeRepo.bench_sync_error && (
                      <div className="code-mrepo-pill code-mrepo-pill--danger" style={{ alignSelf: 'flex-start' }}>
                        最近错误: {activeRepo.bench_sync_error}
                      </div>
                    )}
                  </div>

                  {/* 区块 B：已绑定的架构模块 */}
                  <div className="code-mrepo-drawer-card">
                    <div className="code-mrepo-drawer-card-header">
                      <strong style={{ fontSize: 14, color: 'var(--color-text-primary)' }}>
                        已关联架构元素 ({archModules.length})
                      </strong>
                      {isEmbedded && (
                        <button
                          type="button"
                          onClick={() => navigate('/admin/teams/architecture')}
                          className="btn btn-secondary btn-small"
                        >
                          <Layers size={12} /> 前往架构元素树
                        </button>
                      )}
                    </div>

                    {archModules.length === 0 ? (
                      <div style={{ fontSize: 13, color: 'var(--color-text-secondary)', padding: '8px 0' }}>
                        当前代码仓尚未绑定任何架构功能组或模块。
                      </div>
                    ) : (
                      <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                        {archModules.map(m => (
                          <div key={m.id} className="code-mrepo-module-item">
                            <div style={{ display: 'flex', flexDirection: 'column', gap: 4, minWidth: 0 }}>
                              <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                                <span style={{ fontWeight: 600, fontSize: 13, color: 'var(--color-text-primary)' }}>
                                  {m.full_path}
                                </span>
                                <span className="code-mrepo-pill code-mrepo-pill--primary">
                                  {m.type === 'group' ? '功能组' : '功能模块'}
                                </span>
                                {m.fd_code && (
                                  <span className="code-mrepo-pill code-mrepo-pill--muted">{m.fd_code}</span>
                                )}
                              </div>
                              <div style={{ fontSize: 11, color: 'var(--color-text-secondary)', display: 'flex', gap: 12, flexWrap: 'wrap' }}>
                                <span>标识: {m.identifier}</span>
                                {m.subdirectory && <span>子目录: {m.subdirectory}</span>}
                                {m.build_dir && <span>构建目录: {m.build_dir}</span>}
                              </div>
                            </div>
                            {isEmbedded && (
                              <button
                                type="button"
                                onClick={() => navigate(`/admin/teams/architecture?element_id=${m.id}`)}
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

                  {/* 区块 C：快捷绑定架构模块（仅门户嵌入且具备 bench_admin/super_admin 权限且已纳管 Bench） */}
                  <div className="code-mrepo-drawer-card">
                    <div className="code-mrepo-drawer-card-header">
                      <strong style={{ fontSize: 14, color: 'var(--color-text-primary)' }}>快捷绑定架构模块</strong>
                      {isEmbedded && canManageArch && benchRepo && (
                        <div style={{ display: 'flex', gap: 6 }}>
                          <button
                            type="button"
                            onClick={() => setArchBindMode('existing')}
                            className={`btn btn-small ${archBindMode === 'existing' ? 'btn-primary' : 'btn-secondary'}`}
                          >
                            绑定已有节点
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setArchBindMode('create')
                              if (!archNewParentId && activeRepo.subsystem_id) {
                                setArchNewParentId(activeRepo.subsystem_id)
                              }
                            }}
                            className={`btn btn-small ${archBindMode === 'create' ? 'btn-primary' : 'btn-secondary'}`}
                          >
                            新建模块并绑定
                          </button>
                        </div>
                      )}
                    </div>

                    {!isEmbedded ? (
                      <div style={{ fontSize: 12, color: 'var(--color-text-secondary)' }}>
                        当前为独立运行模式，请在 CodeBench 门户中打开以快捷维护架构模块绑定。
                      </div>
                    ) : !benchRepo ? (
                      <div style={{ fontSize: 12, color: 'var(--color-text-secondary)' }}>
                        请先将该代码仓纳管至 CodeBench 台账，然后即可在此直接绑定架构功能组或模块。
                      </div>
                    ) : !canManageArch ? (
                      <div style={{ fontSize: 12, color: 'var(--color-text-secondary)' }}>
                        当前账号无 CodeBench 架构维护权限（需 bench_admin 或 super_admin），仅支持只读查看与跳转架构树。
                      </div>
                    ) : (
                      <form
                        onSubmit={(e) => handleQuickBindArchModule(e, benchRepo.id)}
                        style={{ display: 'flex', flexDirection: 'column', gap: 12 }}
                      >
                        {archBindMode === 'existing' ? (
                          <div className="code-mrepo-field-group">
                            <label className="code-mrepo-field-label">选择功能组或功能模块 *</label>
                            <select
                              required
                              value={archBindTargetId}
                              onChange={(e) => {
                                const val = e.target.value ? Number(e.target.value) : ''
                                setArchBindTargetId(val)
                                const found = bindableArchNodes.find(n => n.id === val)
                                if (found) {
                                  setArchBindSubdir(found.subdirectory || '')
                                  setArchBindBuildDir(found.build_dir || '')
                                }
                              }}
                              className="code-select w-full"
                            >
                              <option value="">请选择架构元素（功能组 / 功能模块）...</option>
                              {bindableArchNodes.map(n => (
                                <option key={n.id} value={n.id}>
                                  {n.name_cn} [{n.identifier}] ({n.type === 'group' ? '功能组' : '功能模块'})
                                  {n.repo_id ? (n.repo_id === benchRepo.id ? ' [已绑本仓]' : ' [已绑其他仓]') : ' [未绑仓]'}
                                </option>
                              ))}
                            </select>
                          </div>
                        ) : (
                          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
                            <div className="code-mrepo-field-group">
                              <label className="code-mrepo-field-label">父级节点（子系统/功能组） *</label>
                              <select
                                required
                                value={archNewParentId}
                                onChange={(e) => setArchNewParentId(e.target.value ? Number(e.target.value) : '')}
                                className="code-select w-full"
                              >
                                <option value="">请选择父级节点...</option>
                                {parentCandidates.map(p => (
                                  <option key={p.id} value={p.id}>
                                    {p.name_cn} [{p.identifier}] ({p.type === 'subsystem' ? '子系统' : '功能组'})
                                  </option>
                                ))}
                              </select>
                            </div>
                            <div className="code-mrepo-field-group">
                              <label className="code-mrepo-field-label">模块标识 (Identifier) *</label>
                              <input
                                required
                                type="text"
                                placeholder="如 MOD_AUTH"
                                value={archNewIdentifier}
                                onChange={(e) => setArchNewIdentifier(e.target.value)}
                                className="code-input w-full"
                              />
                            </div>
                            <div className="code-mrepo-field-group">
                              <label className="code-mrepo-field-label">中文名称 *</label>
                              <input
                                required
                                type="text"
                                placeholder="如 认证模块"
                                value={archNewNameCn}
                                onChange={(e) => setArchNewNameCn(e.target.value)}
                                className="code-input w-full"
                              />
                            </div>
                            <div className="code-mrepo-field-group">
                              <label className="code-mrepo-field-label">英文名称 *</label>
                              <input
                                required
                                type="text"
                                placeholder="如 Auth Module"
                                value={archNewNameEn}
                                onChange={(e) => setArchNewNameEn(e.target.value)}
                                className="code-input w-full"
                              />
                            </div>
                            <div className="code-mrepo-field-group">
                              <label className="code-mrepo-field-label">所属 FD（可选，如 FD0102）</label>
                              <input
                                type="text"
                                placeholder="FD0102"
                                value={archNewFdCode}
                                onChange={(e) => setArchNewFdCode(e.target.value)}
                                className="code-input w-full"
                              />
                            </div>
                          </div>
                        )}

                        <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
                          <div className="code-mrepo-field-group">
                            <label className="code-mrepo-field-label">代码子目录（可选）</label>
                            <input
                              type="text"
                              placeholder="如 src/auth"
                              value={archBindSubdir}
                              onChange={(e) => setArchBindSubdir(e.target.value)}
                              className="code-input w-full"
                            />
                          </div>
                          <div className="code-mrepo-field-group">
                            <label className="code-mrepo-field-label">构建目录（可选）</label>
                            <input
                              type="text"
                              placeholder="如 build/auth"
                              value={archBindBuildDir}
                              onChange={(e) => setArchBindBuildDir(e.target.value)}
                              className="code-input w-full"
                            />
                          </div>
                        </div>

                        <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
                          <button type="submit" disabled={isBindingArch} className="btn btn-primary btn-small">
                            {isBindingArch ? '提交中...' : archBindMode === 'existing' ? '确认绑定' : '创建并绑定'}
                          </button>
                        </div>
                      </form>
                    )}
                  </div>
                </div>
              )
            })()}
          </>
        )}
      </Drawer>


      {/* MODAL 1: Import Group */}
      <Modal
        open={showGroupModal}
        onClose={() => setShowGroupModal(false)}
        title="引入远程根组"
        width="sm"
        footer={null}
      >
        <form onSubmit={handleCreateGroup} style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          {/* Alert Banner */}
          <div style={{
            padding: '10px 14px',
            background: 'rgba(59, 130, 246, 0.1)',
            border: '1px solid rgba(59, 130, 246, 0.3)',
            borderRadius: 6,
            fontSize: 12,
            color: 'var(--text-main)',
            lineHeight: 1.5,
            display: 'flex',
            gap: 10,
            alignItems: 'flex-start'
          }}>
            <Info size={16} color="#3b82f6" style={{ marginTop: 2, flexShrink: 0 }} />
            <div>
              此功能用于将代码托管平台（CodeHub / GitLab 等）上<b>已存在的顶层根组</b>引入本平台。系统<b>不会</b>在远程平台创建新组。如需引入子组，请在根组导入后点击“同步”按钮递归拉取。
            </div>
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <label style={{ fontSize: 12, fontWeight: 600 }}>组显示名称</label>
            <input 
              type="text" 
              required
              placeholder="例如：后端开发组" 
              value={newGroupName}
              onChange={(e) => setNewGroupName(e.target.value)}
              style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
            />
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <label style={{ fontSize: 12, fontWeight: 600 }}>远程组路径 (Path)</label>
            <input 
              type="text" 
              required
              placeholder="例如：backend (需与托管平台上的 Path 准确一致)" 
              value={newGroupPath}
              onChange={(e) => setNewGroupPath(e.target.value)}
              style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
            />
          </div>

          <div style={{ display: 'flex', gap: 12, justifyContent: 'flex-end', marginTop: 12 }}>
            <button type="button" onClick={() => setShowGroupModal(false)} className="btn btn-secondary">
              取消
            </button>
            <button type="submit" className="btn btn-primary">
              确认引入
            </button>
          </div>
        </form>
      </Modal>

      {/* SIDEBAR DRAWER: Create Repo */}
      <Drawer
        open={showRepoModal}
        onClose={resetRepoForm}
        width="min(640px, 90vw)"
        title="申请新建被管代码仓"
        subtitle="标准化远程仓库配置与安全监控注册"
        bodyStyle={{ padding: 0, display: 'flex', flexDirection: 'column', height: '100%' }}
      >
        {showRepoModal && (
          <form onSubmit={handleCreateRepo} style={{ flex: 1, display: 'flex', flexDirection: 'column', overflow: 'hidden' }}>
            {/* Approval Notice Banner */}
            <div style={{ padding: '14px 24px 0 24px' }}>
              <div style={{
                background: 'rgba(99, 102, 241, 0.08)',
                border: '1px solid rgba(99, 102, 241, 0.25)',
                borderRadius: 8,
                padding: '12px 14px',
                fontSize: 12,
                color: 'var(--text-main)',
                lineHeight: '1.5'
              }}>
                <div style={{ display: 'flex', alignItems: 'flex-start', gap: 8 }}>
                  <AlertCircle size={16} style={{ color: '#6366f1', flexShrink: 0, marginTop: 2 }} />
                  <div>
                    <strong style={{ color: '#818cf8' }}>代码仓创建审批说明：</strong>
                    <div style={{ marginTop: 2, color: 'var(--text-secondary)' }}>
                      代码仓创建一律实行审批制。提交创建申请后，系统将自动生成审批单并转交给团队管理员/审批人。审批核准通过后，系统才会自动在远程 Git 平台拉起物理仓库、初始化主分支（master/main）并配置标准化门禁看护。
                    </div>
                  </div>
                </div>
              </div>
            </div>

            <div style={{ flex: 1, overflowY: 'auto', padding: 24, display: 'flex', flexDirection: 'column', gap: 18 }}>
                {/* 1. 基础配置 */}
                <div style={{ fontSize: 13, fontWeight: 700, color: '#818cf8', borderBottom: '1px solid var(--border-color)', paddingBottom: 6 }}>
                  1. 基础配置
                </div>

                <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <label style={{ fontSize: 12, fontWeight: 600 }}>归属嵌套组 <span style={{ color: '#ef4444' }}>*</span></label>
                    <select 
                      required
                      value={newRepoGroup} 
                      onChange={(e) => setNewRepoGroup(Number(e.target.value))}
                      style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
                    >
                      <option value={0}>请选择归属组织 Group...</option>
                      {groups.filter(g => !g.is_hidden && !isAnyAncestorHidden(g, groups)).map(g => (
                        <option key={g.id} value={g.id}>{g.full_path}</option>
                      ))}
                    </select>
                  </div>

                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <label style={{ fontSize: 12, fontWeight: 600 }}>仓库名称 <span style={{ color: '#ef4444' }}>*</span></label>
                    <input 
                      type="text" 
                      required
                      placeholder="例如：auth-service" 
                      value={newRepoName}
                      onChange={(e) => setNewRepoName(e.target.value)}
                      style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
                    />
                  </div>
                </div>

                <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                  <label style={{ fontSize: 12, fontWeight: 600 }}>主分支名称 (Default Main Branch)</label>
                  <div style={{ display: 'flex', gap: 20, alignItems: 'center', marginTop: 4 }}>
                    <label style={{ display: 'flex', alignItems: 'center', gap: 6, cursor: 'pointer', fontSize: 13 }}>
                      <input 
                        type="radio" 
                        name="defaultBranch" 
                        value="master" 
                        checked={newRepoDefaultBranch === 'master'} 
                        onChange={e => setNewRepoDefaultBranch(e.target.value)} 
                      />
                      <span style={{ fontWeight: 600, color: 'var(--text-main)' }}>master</span>
                      <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>(经典主干)</span>
                    </label>
                    <label style={{ display: 'flex', alignItems: 'center', gap: 6, cursor: 'pointer', fontSize: 13 }}>
                      <input 
                        type="radio" 
                        name="defaultBranch" 
                        value="main" 
                        checked={newRepoDefaultBranch === 'main'} 
                        onChange={e => setNewRepoDefaultBranch(e.target.value)} 
                      />
                      <span style={{ fontWeight: 600, color: 'var(--text-main)' }}>main</span>
                      <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>(标准主干)</span>
                    </label>
                  </div>
                </div>

                {/* 2. 归属与责任人 */}
                <div style={{ fontSize: 13, fontWeight: 700, color: '#818cf8', borderBottom: '1px solid var(--border-color)', paddingBottom: 6, marginTop: 8 }}>
                  2. 归属与责任人
                </div>

                <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
                  <div ref={ownerPickerRef} style={{ display: 'flex', flexDirection: 'column', gap: 6, position: 'relative' }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                      <label style={{ fontSize: 12, fontWeight: 600 }}>责任人 <span style={{ color: '#ef4444' }}>*</span></label>
                      {currentUser && (
                        <button
                          type="button"
                          onClick={() => {
                            if (currentUser.id) {
                              setNewRepoOwnerID(currentUser.id)
                              setOwnerSearchQuery('')
                              setShowOwnerDropdown(false)
                            }
                          }}
                          style={{
                            background: 'none',
                            border: 'none',
                            color: newRepoOwnerID === currentUser.id ? '#10b981' : '#3b82f6',
                            fontSize: 12,
                            cursor: 'pointer',
                            fontWeight: 500,
                            display: 'flex',
                            alignItems: 'center',
                            gap: 2,
                            padding: 0
                          }}
                        >
                          {newRepoOwnerID === currentUser.id ? '✓ 已指派对自己' : '👤 指派给我'}
                        </button>
                      )}
                    </div>
                    <div style={{ position: 'relative' }}>
                      <input
                        type="text"
                        required={!newRepoOwnerID}
                        placeholder={
                          newRepoOwnerID !== '' && systemUsers.find(u => u.id === newRepoOwnerID)
                            ? `${systemUsers.find(u => u.id === newRepoOwnerID)?.name} (${systemUsers.find(u => u.id === newRepoOwnerID)?.employee_id || systemUsers.find(u => u.id === newRepoOwnerID)?.username || systemUsers.find(u => u.id === newRepoOwnerID)?.id})`
                            : '输入姓名或工号搜索...'
                        }
                        value={
                          showOwnerDropdown
                            ? ownerSearchQuery
                            : (newRepoOwnerID !== '' && systemUsers.find(u => u.id === newRepoOwnerID)
                               ? `${systemUsers.find(u => u.id === newRepoOwnerID)?.name} (${systemUsers.find(u => u.id === newRepoOwnerID)?.employee_id || systemUsers.find(u => u.id === newRepoOwnerID)?.username || systemUsers.find(u => u.id === newRepoOwnerID)?.id})`
                               : ownerSearchQuery)
                        }
                        onFocus={() => {
                          setShowOwnerDropdown(true)
                          setOwnerSearchQuery('')
                        }}
                        onChange={(e) => {
                          setOwnerSearchQuery(e.target.value)
                          setShowOwnerDropdown(true)
                          if (!e.target.value) {
                            setNewRepoOwnerID('')
                          }
                        }}
                        style={{
                          width: '100%',
                          padding: '8px 30px 8px 12px',
                          background: 'var(--bg-primary)',
                          border: '1px solid var(--border-color)',
                          borderRadius: 6,
                          color: 'var(--text-main)',
                          fontSize: 13
                        }}
                      />
                      {newRepoOwnerID !== '' ? (
                        <button
                          type="button"
                          onClick={() => {
                            setNewRepoOwnerID('')
                            setOwnerSearchQuery('')
                          }}
                          style={{
                            position: 'absolute', right: 8, top: '50%', transform: 'translateY(-50%)',
                            background: 'none', border: 'none', color: '#94a3b8', cursor: 'pointer', padding: 2, display: 'flex', alignItems: 'center'
                          }}
                          title="清除选中"
                        >
                          <X size={14} />
                        </button>
                      ) : (
                        <Search size={14} style={{ position: 'absolute', right: 10, top: '50%', transform: 'translateY(-50%)', color: '#94a3b8', pointerEvents: 'none' }} />
                      )}
                    </div>

                    {showOwnerDropdown && (
                        <div className="code-mrepo-dropdown">
                          {currentUser && (!ownerSearchQuery || currentUser.name?.includes(ownerSearchQuery) || (currentUser.email && currentUser.email.includes(ownerSearchQuery))) && (
                            <div
                              onClick={() => {
                                if (currentUser.id) {
                                  setNewRepoOwnerID(currentUser.id)
                                  setShowOwnerDropdown(false)
                                  setOwnerSearchQuery('')
                                }
                              }}
                              style={{
                                padding: '8px 12px', cursor: 'pointer', fontSize: 13,
                                display: 'flex', justifyContent: 'space-between', alignItems: 'center',
                                borderBottom: '1px dashed var(--border-color, rgba(255,255,255,0.1))',
                                background: currentUser.id === Number(newRepoOwnerID) ? 'rgba(37,99,235,0.12)' : 'rgba(59,130,246,0.04)',
                                color: 'var(--text-main)'
                              }}
                              onMouseEnter={e => e.currentTarget.style.background = 'rgba(59,130,246,0.1)'}
                              onMouseLeave={e => e.currentTarget.style.background = currentUser.id === Number(newRepoOwnerID) ? 'rgba(37,99,235,0.12)' : 'rgba(59,130,246,0.04)'}
                            >
                              <span>
                                <span style={{ fontWeight: 600, color: '#3b82f6' }}>⭐ 我 (当前账号: {currentUser.name})</span>
                                <span style={{ color: '#94a3b8', marginLeft: 6, fontSize: 12 }}>({(currentUser as SystemUserOption).employee_id || currentUser.id})</span>
                              </span>
                              <span style={{ fontSize: 11, padding: '2px 6px', borderRadius: 4, background: 'rgba(59,130,246,0.1)', color: '#3b82f6', fontWeight: 500 }}>
                                快捷指派
                              </span>
                            </div>
                          )}

                          {systemUsers
                            .filter(u => !currentUser || u.id !== currentUser.id)
                            .filter(u => {
                              if (!ownerSearchQuery.trim()) return true
                              const q = ownerSearchQuery.toLowerCase()
                              return (
                                u.name.toLowerCase().includes(q) ||
                                (u.username && u.username.toLowerCase().includes(q)) ||
                                (u.email && u.email.toLowerCase().includes(q)) ||
                                (u.employee_id && u.employee_id.toLowerCase().includes(q))
                              )
                            })
                            .slice(0, 100)
                            .map(u => (
                              <div
                                key={u.id}
                                onClick={() => {
                                  setNewRepoOwnerID(u.id)
                                  setShowOwnerDropdown(false)
                                  setOwnerSearchQuery('')
                                }}
                                style={{
                                  padding: '8px 12px',
                                  cursor: 'pointer',
                                  fontSize: 13,
                                  background: u.id === Number(newRepoOwnerID) ? 'rgba(37,99,235,0.12)' : 'transparent',
                                  color: 'var(--text-main)',
                                  display: 'flex',
                                  justifyContent: 'space-between',
                                  alignItems: 'center',
                                  borderBottom: '1px solid rgba(255,255,255,0.04)'
                                }}
                                onMouseEnter={(e) => {
                                  if (newRepoOwnerID !== u.id) e.currentTarget.style.background = 'rgba(255,255,255,0.06)'
                                }}
                                onMouseLeave={(e) => {
                                  if (newRepoOwnerID !== u.id) e.currentTarget.style.background = u.id === Number(newRepoOwnerID) ? 'rgba(37,99,235,0.12)' : 'transparent'
                                }}
                              >
                                <span>
                                  <span style={{ fontWeight: 500 }}>{u.name}</span>
                                  <span style={{ color: '#94a3b8', marginLeft: 6, fontSize: 12 }}>({u.employee_id || u.username || u.id})</span>
                                </span>
                                {u.department_name && (
                                  <span style={{ color: '#94a3b8', fontSize: 12 }} title={u.department_name}>
                                    {getShortDepartmentPath(u.department_name, 2)}
                                  </span>
                                )}
                              </div>
                            ))}
                          {systemUsers.filter(u => {
                            if (!ownerSearchQuery.trim()) return true
                            const q = ownerSearchQuery.toLowerCase()
                            return (
                              u.name.toLowerCase().includes(q) ||
                              (u.username && u.username.toLowerCase().includes(q)) ||
                              (u.email && u.email.toLowerCase().includes(q)) ||
                              (u.employee_id && u.employee_id.toLowerCase().includes(q))
                            )
                          }).length === 0 && (!currentUser || (ownerSearchQuery && !currentUser.name?.includes(ownerSearchQuery))) && (
                            <div style={{ padding: 12, fontSize: 12, color: '#94a3b8', textAlign: 'center' }}>
                              未找到匹配的人员
                            </div>
                          )}
                        </div>
                    )}
                  </div>

                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <label style={{ fontSize: 12, fontWeight: 600 }}>所属部门 <span style={{ color: '#ef4444' }}>*</span></label>
                    <DepartmentTreeSelect
                      departments={systemDepartments}
                      value={newRepoDepartmentID === '' ? null : newRepoDepartmentID}
                      onChange={(val) => setNewRepoDepartmentID(val ?? '')}
                      placeholder="请选择所属部门..."
                      allowClear
                    />
                  </div>
                </div>

                <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <label style={{ fontSize: 12, fontWeight: 600 }}>归属产品 / 系统</label>
                    <select
                      value={newRepoProductID}
                      onChange={(e) => {
                        const nextProd = e.target.value ? Number(e.target.value) : ''
                        setNewRepoProductID(nextProd)
                        if (nextProd !== '' && newRepoSubsystemID !== '') {
                          const curSub = systemSubsystems.find(s => s.id === Number(newRepoSubsystemID))
                          if (curSub && curSub.parent_id !== nextProd) {
                            setNewRepoSubsystemID('')
                          }
                        }
                      }}
                      style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
                    >
                      <option value="">全部产品/系统</option>
                      {systemProducts.map(p => (
                        <option key={p.id} value={p.id}>{p.name}</option>
                      ))}
                    </select>
                  </div>

                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <label style={{ fontSize: 12, fontWeight: 600 }}>归属子系统 <span style={{ color: 'var(--color-danger)' }}>*</span></label>
                    <select 
                      required
                      value={newRepoSubsystemID} 
                      onChange={(e) => {
                        const nextSubId = e.target.value ? Number(e.target.value) : ''
                        setNewRepoSubsystemID(nextSubId)
                        if (nextSubId !== '') {
                          const subObj = systemSubsystems.find(s => s.id === nextSubId)
                          if (subObj?.parent_id && newRepoProductID === '') {
                            setNewRepoProductID(subObj.parent_id)
                          }
                        }
                      }}
                      style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
                    >
                      <option value="">请选择归属子系统...</option>
                      {systemSubsystems
                        .filter(s => !newRepoProductID || s.parent_id === newRepoProductID)
                        .map(s => {
                          const display = (!newRepoProductID && systemProducts.length > 1 && s.product_name)
                            ? `[${s.product_name}] ${s.name}`
                            : s.name
                          return <option key={s.id} value={s.id}>{display}</option>
                        })}
                    </select>
                  </div>
                </div>

                {/* 3. 技术规格与分类 */}
                <div style={{ fontSize: 13, fontWeight: 700, color: '#818cf8', borderBottom: '1px solid var(--border-color)', paddingBottom: 6, marginTop: 8 }}>
                  3. 技术规格与分类
                </div>

                <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <label style={{ fontSize: 12, fontWeight: 600 }}>主要编程语言</label>
                    <select 
                      value={newRepoLanguage} 
                      onChange={(e) => setNewRepoLanguage(e.target.value)}
                      style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
                    >
                      <option value="C">C</option>
                      <option value="C++">C++</option>
                      <option value="Python">Python</option>
                      <option value="Java">Java</option>
                      <option value="Shell/Bash">Shell / Bash</option>
                      <option value="Go">Go</option>
                      <option value="Rust">Rust</option>
                      <option value="其它">其它 (Other)</option>
                    </select>
                  </div>

                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <label style={{ fontSize: 12, fontWeight: 600 }}>设备 / 架构分类 <span style={{ color: 'var(--text-secondary)', fontWeight: 400 }}>(多选)</span></label>
                    <div style={{
                      display: 'flex', flexWrap: 'wrap', gap: 12, alignItems: 'center',
                      padding: '8px 12px', background: 'var(--bg-primary)',
                      border: '1px solid var(--border-color)', borderRadius: 6, minHeight: 38
                    }}>
                      {[
                        { code: 'SCH', label: '上位机' },
                        { code: 'LCH', label: '下位机' },
                        { code: 'DHH', label: '数据机' },
                        { code: 'OTHER', label: '其它' }
                      ].map(({ code, label }) => {
                        const checked = newRepoMachineTypes.includes(code)
                        return (
                          <label key={code} style={{ display: 'inline-flex', alignItems: 'center', gap: 6, cursor: 'pointer', fontSize: 13, color: 'var(--text-main)', userSelect: 'none', margin: 0 }}>
                            <input
                              type="checkbox"
                              checked={checked}
                              onChange={(e) => {
                                if (e.target.checked) {
                                  setNewRepoMachineTypes(prev => [...prev, code])
                                } else {
                                  setNewRepoMachineTypes(prev => prev.filter(t => t !== code))
                                }
                              }}
                              style={{ width: 'auto', cursor: 'pointer' }}
                            />
                            <span>{label}</span>
                          </label>
                        )
                      })}
                    </div>
                  </div>
                </div>

                <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                  <label style={{ fontSize: 12, fontWeight: 600 }}>TAG (标签)</label>
                  <input 
                    type="text" 
                    placeholder="多个标签英文逗号隔开，例如: core, auth, microservice" 
                    value={newRepoTags}
                    onChange={(e) => setNewRepoTags(e.target.value)}
                    style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
                  />
                </div>

                <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                  <label style={{ fontSize: 12, fontWeight: 600 }}>详细描述</label>
                  <textarea 
                    rows={3}
                    placeholder="请输入代码仓业务背景、核心职责与维护说明..." 
                    value={newRepoDescription}
                    onChange={(e) => setNewRepoDescription(e.target.value)}
                    style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)', resize: 'vertical' }}
                  />
                </div>

                <label
                  className="code-mrepo-drawer-card"
                  style={{ flexDirection: 'row', alignItems: 'center', gap: 10, padding: '10px 14px', cursor: 'pointer' }}
                >
                  <input
                    type="checkbox"
                    checked={newRepoSyncToBench}
                    onChange={(e) => setNewRepoSyncToBench(e.target.checked)}
                    style={{ width: 'auto', cursor: 'pointer' }}
                  />
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
                    <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--color-text-primary)' }}>
                      审批核准后自动同步纳管至 CodeBench 共享台账
                    </span>
                    <span style={{ fontSize: 11, color: 'var(--color-text-secondary)' }}>
                      推荐开启：同步后可直接关联四级架构模块并参与安全/架构分析
                    </span>
                  </div>
                </label>
              </div>

              {/* Drawer Footer */}
              <div style={{
                padding: '16px 24px',
                borderTop: '1px solid var(--border-color)',
                display: 'flex',
                gap: 12,
                justifyContent: 'flex-end',
                background: 'rgba(0, 0, 0, 0.2)'
              }}>
                <button type="button" onClick={resetRepoForm} className="btn btn-secondary">
                  取消
                </button>
                <button type="submit" className="btn btn-primary">
                  提交创建申请
                </button>
              </div>
            </form>
          )}
        </Drawer>

      {/* MODAL 3: Create Branch */}
      <Modal
        open={showBranchModal}
        onClose={() => setShowBranchModal(false)}
        title="新建保护 feature 开发分支"
        width="sm"
        footer={null}
      >
        <form onSubmit={handleCreateBranch} style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <label style={{ fontSize: 12, fontWeight: 600 }}>分支名称</label>
            <input 
              type="text" 
              required
              placeholder="必须以 'feature' 开头，例如 feature/payment" 
              value={newBranchName}
              onChange={(e) => {
                setNewBranchName(e.target.value)
                if (e.target.value && !e.target.value.startsWith('feature')) {
                  setBranchNameError('警告：必须以 "feature" 前缀开头')
                } else {
                  setBranchNameError('')
                }
              }}
              style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
            />
            {branchNameError && <span style={{ color: '#ef4444', fontSize: 11, fontWeight: 600 }}>{branchNameError}</span>}
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <label style={{ fontSize: 12, fontWeight: 600 }}>拉取源基线 (Source Ref)</label>
            <input 
              type="text" 
              required
              placeholder="例如 master 或 main" 
              value={newBranchSource}
              onChange={(e) => setNewBranchSource(e.target.value)}
              style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
            />
          </div>

          <div style={{ display: 'flex', gap: 12, justifyContent: 'flex-end', marginTop: 12 }}>
            <button type="button" onClick={() => setShowBranchModal(false)} className="btn btn-secondary">
              取消
            </button>
            <button type="submit" disabled={isCreatingBranch || !!branchNameError} className="btn btn-primary">
              {isCreatingBranch ? '拉取并锁定中...' : '提交创建'}
            </button>
          </div>
        </form>
      </Modal>

      {/* MODAL 4: Add ACL Member */}
      <Modal
        open={showAddAclModal}
        onClose={() => setShowAddAclModal(false)}
        title="为被管仓新增成员/群组授权"
        width="sm"
        footer={null}
      >
        <form onSubmit={handleAddAcl} style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <div style={{ display: 'flex', gap: 16 }}>
            <label style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 13 }}>
              <input 
                type="radio" 
                name="principal_type" 
                checked={newAclPrincipalType === 'user'} 
                onChange={() => setNewAclPrincipalType('user')} 
              /> 👤 授权给个人
            </label>
            <label style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 13 }}>
              <input 
                type="radio" 
                name="principal_type" 
                checked={newAclPrincipalType === 'user_group'} 
                onChange={() => setNewAclPrincipalType('user_group')} 
              /> 👥 授权给外部群组
            </label>
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <label style={{ fontSize: 12, fontWeight: 600 }}>主体系统唯一 ID (Principal ID)</label>
            <input 
              type="number" 
              required
              placeholder="例如用户或外部群组在系统中的自增 ID" 
              value={newAclPrincipalID || ''}
              onChange={(e) => setNewAclPrincipalID(Number(e.target.value))}
              style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
            />
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <label style={{ fontSize: 12, fontWeight: 600 }}>主体名称 (Principal Name)</label>
            <input 
              type="text" 
              required
              placeholder="缓存用于看板展示的名称" 
              value={newAclPrincipalName}
              onChange={(e) => setNewAclPrincipalName(e.target.value)}
              style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
            />
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <label style={{ fontSize: 12, fontWeight: 600 }}>Git平台授权级别</label>
            <select 
              value={newAclLevel} 
              onChange={(e) => setNewAclLevel(Number(e.target.value))}
              style={{ padding: '8px 12px', background: 'var(--bg-primary)', border: '1px solid var(--border-color)', borderRadius: 6, color: 'var(--text-main)' }}
            >
              <option value={10}>📖 Reporter (只读查看)</option>
              <option value={30}>🛠️ Developer (开发者，允许在受限范围内通过MR提交)</option>
              <option value={50}>👑 Owner (拥有者，拥有最高修改及删除权)</option>
            </select>
          </div>

          <div style={{ display: 'flex', gap: 12, justifyContent: 'flex-end', marginTop: 12 }}>
            <button type="button" onClick={() => setShowAddAclModal(false)} className="btn btn-secondary">
              取消
            </button>
            <button type="submit" className="btn btn-primary">
              提交授权并同步
            </button>
          </div>
        </form>
      </Modal>

      {/* DRAWER: Single Edit Repo Metadata */}
      <Drawer
        open={!!editingRepo}
        onClose={() => setEditingRepo(null)}
        title={editingRepo ? `编辑代码仓元数据：${editingRepo.name}` : '编辑代码仓元数据'}
        subtitle="以被管仓为权威事实源，开启纳管后保存即单向推送至 CodeBench"
        width="min(680px, 92vw)"
        footer={
          <div style={{ display: 'flex', gap: 12, justifyContent: 'flex-end', width: '100%' }}>
            <button
              type="button"
              onClick={() => setEditingRepo(null)}
              disabled={isSavingEdit}
              className="btn btn-secondary"
            >
              取消
            </button>
            <button
              type="submit"
              form="managed-repo-edit-form"
              disabled={isSavingEdit}
              className="btn btn-primary"
            >
              {isSavingEdit ? '保存并同步中...' : '保存并同步'}
            </button>
          </div>
        }
      >
        {editingRepo && (
          <form
            id="managed-repo-edit-form"
            onSubmit={handleSaveEditRepo}
            style={{ display: 'flex', flexDirection: 'column', gap: 16 }}
          >
            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
              <div className="code-mrepo-field-group">
                <label className="code-mrepo-field-label">项目责任人 *</label>
                <select
                  required
                  value={editForm.owner_id}
                  onChange={(e) => setEditForm(prev => ({ ...prev, owner_id: e.target.value ? Number(e.target.value) : '' }))}
                  className="code-select w-full"
                >
                  <option value="">请选择责任人...</option>
                  {systemUsers.map(u => (
                    <option key={u.id} value={u.id}>
                      {u.name} ({u.employee_id || u.username || u.id})
                    </option>
                  ))}
                </select>
              </div>

              <div className="code-mrepo-field-group">
                <label className="code-mrepo-field-label">所属部门</label>
                <DepartmentTreeSelect
                  departments={systemDepartments}
                  value={editForm.department_id === '' ? null : editForm.department_id}
                  onChange={(val) => setEditForm(prev => ({ ...prev, department_id: val ?? '' }))}
                  placeholder="未分配部门（清空将同步清除）"
                  allowClear
                />
              </div>
            </div>

            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
              <div className="code-mrepo-field-group">
                <label className="code-mrepo-field-label">归属产品 / 系统</label>
                <select
                  value={editProductID}
                  onChange={(e) => {
                    const nextProd = e.target.value ? Number(e.target.value) : ''
                    setEditProductID(nextProd)
                    if (nextProd !== '' && editForm.subsystem_id !== '') {
                      const curSub = systemSubsystems.find(s => s.id === Number(editForm.subsystem_id))
                      if (curSub && curSub.parent_id !== nextProd) {
                        setEditForm(prev => ({ ...prev, subsystem_id: '' }))
                      }
                    }
                  }}
                  className="code-select w-full"
                >
                  <option value="">全部产品/系统</option>
                  {systemProducts.map(p => (
                    <option key={p.id} value={p.id}>{p.name}</option>
                  ))}
                </select>
              </div>

              <div className="code-mrepo-field-group">
                <label className="code-mrepo-field-label">归属子系统</label>
                <select
                  value={editForm.subsystem_id}
                  onChange={(e) => {
                    const nextSubId = e.target.value ? Number(e.target.value) : ''
                    setEditForm(prev => ({ ...prev, subsystem_id: nextSubId }))
                    if (nextSubId !== '') {
                      const subObj = systemSubsystems.find(s => s.id === nextSubId)
                      if (subObj?.parent_id && editProductID === '') {
                        setEditProductID(subObj.parent_id)
                      }
                    }
                  }}
                  className="code-select w-full"
                >
                  <option value="">未绑定子系统（清空将同步清除）</option>
                  {systemSubsystems
                    .filter(s => !editProductID || s.parent_id === editProductID)
                    .map(s => (
                      <option key={s.id} value={s.id}>
                        {!editProductID && s.product_name ? `[${s.product_name}] ${s.name}` : s.name}
                      </option>
                    ))}
                </select>
              </div>
            </div>

            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
              <div className="code-mrepo-field-group">
                <label className="code-mrepo-field-label">主干分支 (Default Branch) *</label>
                <input
                  required
                  type="text"
                  value={editForm.default_branch}
                  onChange={(e) => setEditForm(prev => ({ ...prev, default_branch: e.target.value }))}
                  placeholder="例如 master 或 main"
                  className="code-input w-full"
                />
              </div>

              <div className="code-mrepo-field-group">
                <label className="code-mrepo-field-label">主要编程语言</label>
                <select
                  value={editForm.language}
                  onChange={(e) => setEditForm(prev => ({ ...prev, language: e.target.value }))}
                  className="code-select w-full"
                >
                  {['C', 'C++', 'Python', 'Java', 'Shell/Bash', 'Go', 'Rust', 'TypeScript', '其它'].map(lang => (
                    <option key={lang} value={lang}>{lang}</option>
                  ))}
                </select>
              </div>
            </div>

            <div className="code-mrepo-field-group">
              <label className="code-mrepo-field-label">设备 / 架构分类（多选）</label>
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 14, padding: '8px 12px', borderRadius: 6, border: '1px solid var(--color-border-primary)', background: 'var(--color-bg-app)' }}>
                {[
                  { code: 'SCH', label: '上位机' },
                  { code: 'LCH', label: '下位机' },
                  { code: 'DHH', label: '数据机' },
                  { code: 'OTHER', label: '其它' },
                ].map(({ code, label }) => {
                  const checked = editForm.machine_types.includes(code)
                  return (
                    <label key={code} style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 13, cursor: 'pointer', margin: 0 }}>
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={(e) => {
                          setEditForm(prev => ({
                            ...prev,
                            machine_types: e.target.checked
                              ? [...prev.machine_types, code]
                              : prev.machine_types.filter(t => t !== code),
                          }))
                        }}
                      />
                      <span>{label}</span>
                    </label>
                  )
                })}
              </div>
            </div>

            <div className="code-mrepo-field-group">
              <label className="code-mrepo-field-label">TAG（英文逗号隔开）</label>
              <input
                type="text"
                value={editForm.tags}
                onChange={(e) => setEditForm(prev => ({ ...prev, tags: e.target.value }))}
                placeholder="例如: core, auth"
                className="code-input w-full"
              />
            </div>

            <div className="code-mrepo-field-group">
              <label className="code-mrepo-field-label">相关人员（抄送巡检报告）</label>
              {editForm.related_members.length > 0 && (
                <div className="code-mrepo-tag-list">
                  {editForm.related_members.map(memberKey => {
                    const matchedUser = systemUsers.find(
                      u => u.employee_id === memberKey || u.username === memberKey || String(u.id) === memberKey
                    )
                    return (
                      <span key={memberKey} className="code-mrepo-member-chip">
                        <span>{matchedUser ? `${matchedUser.name} (${memberKey})` : memberKey}</span>
                        <button
                          type="button"
                          onClick={() => setEditForm(prev => ({
                            ...prev,
                            related_members: prev.related_members.filter(m => m !== memberKey),
                          }))}
                          className="code-mrepo-member-remove"
                          title="移除"
                        >
                          <X size={12} />
                        </button>
                      </span>
                    )
                  })}
                </div>
              )}
              <div style={{ position: 'relative' }}>
                <input
                  type="text"
                  value={editMemberQuery}
                  onChange={(e) => setEditMemberQuery(e.target.value)}
                  placeholder="输入姓名/工号检索添加相关人员..."
                  className="code-input w-full"
                />
                {editMemberQuery.trim() && (
                  <div className="code-mrepo-dropdown">
                    {systemUsers
                      .filter(u => {
                        const q = editMemberQuery.trim().toLowerCase()
                        return (
                          u.name.toLowerCase().includes(q) ||
                          (u.username && u.username.toLowerCase().includes(q)) ||
                          (u.employee_id && u.employee_id.toLowerCase().includes(q))
                        )
                      })
                      .slice(0, 20)
                      .map(u => {
                        const key = u.employee_id || u.username || String(u.id)
                        const already = editForm.related_members.includes(key)
                        return (
                          <div
                            key={u.id}
                            onClick={() => {
                              if (!already) {
                                setEditForm(prev => ({
                                  ...prev,
                                  related_members: [...prev.related_members, key],
                                }))
                              }
                              setEditMemberQuery('')
                            }}
                            className="code-mrepo-dropdown-item"
                          >
                            <span>{u.name} ({key})</span>
                            <span style={{ fontSize: 11, color: 'var(--color-text-secondary)' }}>
                              {already ? '已添加' : '点击添加'}
                            </span>
                          </div>
                        )
                      })}
                  </div>
                )}
              </div>
            </div>

            <div className="code-mrepo-field-group">
              <label className="code-mrepo-field-label">描述信息</label>
              <textarea
                rows={3}
                value={editForm.description}
                onChange={(e) => setEditForm(prev => ({ ...prev, description: e.target.value }))}
                className="code-textarea w-full"
              />
            </div>

            <label
              className="code-mrepo-drawer-card"
              style={{ flexDirection: 'row', alignItems: 'center', gap: 10, padding: '10px 14px', cursor: 'pointer' }}
            >
              <input
                type="checkbox"
                checked={editForm.sync_to_bench}
                onChange={(e) => setEditForm(prev => ({ ...prev, sync_to_bench: e.target.checked }))}
                style={{ width: 'auto', cursor: 'pointer' }}
              />
              <div style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
                <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--color-text-primary)' }}>
                  同步纳管至 CodeBench 共享台账
                </span>
                <span style={{ fontSize: 11, color: 'var(--color-text-secondary)' }}>
                  取消勾选后保存将在 CodeBench 台账中软停用该代码仓（保留历史关联记录）
                </span>
              </div>
            </label>
          </form>
        )}
      </Drawer>

      {/* DRAWER: Batch Edit Metadata */}
      <Drawer
        open={showBatchEditDrawer}
        onClose={() => setShowBatchEditDrawer(false)}
        title={`批量编辑元数据 (${selectedRepoIds.length} 个代码仓)`}
        subtitle="仅对勾选“启用修改”的字段执行覆盖更新，未勾选字段保持原值"
        width="min(620px, 92vw)"
        footer={
          <div style={{ display: 'flex', gap: 12, justifyContent: 'flex-end', width: '100%' }}>
            <button
              type="button"
              onClick={() => setShowBatchEditDrawer(false)}
              disabled={isSavingBatchEdit}
              className="btn btn-secondary"
            >
              取消
            </button>
            <button
              type="submit"
              form="managed-repo-batch-edit-form"
              disabled={isSavingBatchEdit}
              className="btn btn-primary"
            >
              {isSavingBatchEdit ? '批量保存中...' : '确认批量更新'}
            </button>
          </div>
        }
      >
        <form
          id="managed-repo-batch-edit-form"
          onSubmit={handleSaveBatchEdit}
          style={{ display: 'flex', flexDirection: 'column', gap: 14 }}
        >
          {/* 责任人 */}
          <div className="code-mrepo-drawer-card" style={{ padding: 12 }}>
            <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, fontWeight: 600, cursor: 'pointer' }}>
              <input
                type="checkbox"
                checked={batchEditForm.enabled.owner_id}
                onChange={(e) => setBatchEditForm(prev => ({ ...prev, enabled: { ...prev.enabled, owner_id: e.target.checked } }))}
              />
              <span>启用修改：项目责任人</span>
            </label>
            {batchEditForm.enabled.owner_id && (
              <select
                required
                value={batchEditForm.owner_id}
                onChange={(e) => setBatchEditForm(prev => ({ ...prev, owner_id: e.target.value ? Number(e.target.value) : '' }))}
                className="code-select w-full"
              >
                <option value="">请选择责任人...</option>
                {systemUsers.map(u => (
                  <option key={u.id} value={u.id}>
                    {u.name} ({u.employee_id || u.username || u.id})
                  </option>
                ))}
              </select>
            )}
          </div>

          {/* 所属部门 */}
          <div className="code-mrepo-drawer-card" style={{ padding: 12 }}>
            <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, fontWeight: 600, cursor: 'pointer' }}>
              <input
                type="checkbox"
                checked={batchEditForm.enabled.department_id}
                onChange={(e) => setBatchEditForm(prev => ({ ...prev, enabled: { ...prev.enabled, department_id: e.target.checked } }))}
              />
              <span>启用修改：所属部门</span>
            </label>
            {batchEditForm.enabled.department_id && (
              <DepartmentTreeSelect
                departments={systemDepartments}
                value={batchEditForm.department_id === '' ? null : batchEditForm.department_id}
                onChange={(val) => setBatchEditForm(prev => ({ ...prev, department_id: val ?? '' }))}
                placeholder="未分配部门（保留空白表示清空部门）"
                allowClear
              />
            )}
          </div>

          {/* 归属子系统 */}
          <div className="code-mrepo-drawer-card" style={{ padding: 12 }}>
            <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, fontWeight: 600, cursor: 'pointer' }}>
              <input
                type="checkbox"
                checked={batchEditForm.enabled.subsystem_id}
                onChange={(e) => setBatchEditForm(prev => ({ ...prev, enabled: { ...prev.enabled, subsystem_id: e.target.checked } }))}
              />
              <span>启用修改：归属子系统</span>
            </label>
            {batchEditForm.enabled.subsystem_id && (
              <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
                <select
                  value={batchProductID}
                  onChange={(e) => {
                    const nextProd = e.target.value ? Number(e.target.value) : ''
                    setBatchProductID(nextProd)
                    setBatchEditForm(prev => ({ ...prev, subsystem_id: '' }))
                  }}
                  className="code-select w-full"
                >
                  <option value="">全部产品/系统</option>
                  {systemProducts.map(p => (
                    <option key={p.id} value={p.id}>{p.name}</option>
                  ))}
                </select>
                <select
                  value={batchEditForm.subsystem_id}
                  onChange={(e) => setBatchEditForm(prev => ({ ...prev, subsystem_id: e.target.value ? Number(e.target.value) : '' }))}
                  className="code-select w-full"
                >
                  <option value="">清空子系统关联</option>
                  {systemSubsystems
                    .filter(s => !batchProductID || s.parent_id === batchProductID)
                    .map(s => (
                      <option key={s.id} value={s.id}>
                        {!batchProductID && s.product_name ? `[${s.product_name}] ${s.name}` : s.name}
                      </option>
                    ))}
                </select>
              </div>
            )}
          </div>

          {/* 默认主分支 */}
          <div className="code-mrepo-drawer-card" style={{ padding: 12 }}>
            <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, fontWeight: 600, cursor: 'pointer' }}>
              <input
                type="checkbox"
                checked={batchEditForm.enabled.default_branch}
                onChange={(e) => setBatchEditForm(prev => ({ ...prev, enabled: { ...prev.enabled, default_branch: e.target.checked } }))}
              />
              <span>启用修改：主干分支</span>
            </label>
            {batchEditForm.enabled.default_branch && (
              <input
                type="text"
                required
                value={batchEditForm.default_branch}
                onChange={(e) => setBatchEditForm(prev => ({ ...prev, default_branch: e.target.value }))}
                placeholder="例如 master 或 main"
                className="code-input w-full"
              />
            )}
          </div>

          {/* 编程语言 */}
          <div className="code-mrepo-drawer-card" style={{ padding: 12 }}>
            <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, fontWeight: 600, cursor: 'pointer' }}>
              <input
                type="checkbox"
                checked={batchEditForm.enabled.language}
                onChange={(e) => setBatchEditForm(prev => ({ ...prev, enabled: { ...prev.enabled, language: e.target.checked } }))}
              />
              <span>启用修改：主要编程语言</span>
            </label>
            {batchEditForm.enabled.language && (
              <select
                value={batchEditForm.language}
                onChange={(e) => setBatchEditForm(prev => ({ ...prev, language: e.target.value }))}
                className="code-select w-full"
              >
                {['C', 'C++', 'Python', 'Java', 'Shell/Bash', 'Go', 'Rust', 'TypeScript', '其它'].map(lang => (
                  <option key={lang} value={lang}>{lang}</option>
                ))}
              </select>
            )}
          </div>

          {/* 机器类型 */}
          <div className="code-mrepo-drawer-card" style={{ padding: 12 }}>
            <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, fontWeight: 600, cursor: 'pointer' }}>
              <input
                type="checkbox"
                checked={batchEditForm.enabled.machine_type}
                onChange={(e) => setBatchEditForm(prev => ({ ...prev, enabled: { ...prev.enabled, machine_type: e.target.checked } }))}
              />
              <span>启用修改：设备 / 架构分类</span>
            </label>
            {batchEditForm.enabled.machine_type && (
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 14 }}>
                {[
                  { code: 'SCH', label: '上位机' },
                  { code: 'LCH', label: '下位机' },
                  { code: 'DHH', label: '数据机' },
                  { code: 'OTHER', label: '其它' },
                ].map(({ code, label }) => {
                  const checked = batchEditForm.machine_types.includes(code)
                  return (
                    <label key={code} style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 13, cursor: 'pointer', margin: 0 }}>
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={(e) => {
                          setBatchEditForm(prev => ({
                            ...prev,
                            machine_types: e.target.checked
                              ? [...prev.machine_types, code]
                              : prev.machine_types.filter(t => t !== code),
                          }))
                        }}
                      />
                      <span>{label}</span>
                    </label>
                  )
                })}
              </div>
            )}
          </div>
        </form>
      </Drawer>
    </div>
  )
}
