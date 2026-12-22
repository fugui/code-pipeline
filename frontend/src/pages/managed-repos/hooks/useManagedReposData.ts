import { useState, useEffect, useCallback, useMemo, useRef } from 'react'
import type React from 'react'
import { useSearchParams } from 'react-router-dom'
import { usePagination, type Department } from '@code/common'
import {
  computeManagedRepoLinkageStats,
  matchesLinkageFilter,
  parseManagedRepoDeepLink,
  type LinkageFilterKey,
  type ManagedDrawerTab,
  type ManagedRepoLinkageItem,
} from '../../../utils/managedRepoLinkage'
import { matchesComplianceFilter } from '../../../utils/complianceHelpers'
import { STANDARD_EXEMPT_TAGS } from '../../../utils/governanceHelpers'
import {
  getComplianceDefaultRules,
  getErrorMessage,
  getManagedLinkageSummary,
  getManagedRepoArchTree,
  getSystemOptions,
  listComplianceReports,
  listManagedGroups,
  listManagedRepos,
} from '../../../api'
import type { ArchTreeNodeOption, ComplianceRule, RepoComplianceReport } from '../../../types'
import {
  getCurrentUser,
  getGroupAncestorIds,
  isAnyAncestorHidden,
  mergeExpandedGroupIds,
  sortGroupsAsTree,
  type ManagedGroup,
  type ManagedRepository,
  type RepoSortField,
  type SortOrder,
  type SystemProductOption,
  type SystemSubsystemOption,
  type SystemUserOption,
} from '../types'

export interface UseManagedReposDataParams {
  apiBase: string
  token: string
  showToast: (type: 'success' | 'error' | 'warning', text: string) => void
  onDeepLinkOpenRef: React.MutableRefObject<((repo: ManagedRepository, tab: ManagedDrawerTab) => void) | null>
}

export function useManagedReposData({
  apiBase,
  token,
  showToast,
  onDeepLinkOpenRef,
}: UseManagedReposDataParams) {
  const [groups, setGroups] = useState<ManagedGroup[]>([])
  const [repos, setRepos] = useState<ManagedRepository[]>([])
  const [selectedGroup, setSelectedGroup] = useState<ManagedGroup | null>(null)
  const [linkageMap, setLinkageMap] = useState<Record<string, ManagedRepoLinkageItem>>({})
  const [linkageFilter, setLinkageFilter] = useState<LinkageFilterKey>('all')
  const [complianceMap, setComplianceMap] = useState<Record<string, RepoComplianceReport>>({})
  const [complianceRules, setComplianceRules] = useState<ComplianceRule[]>([])
  const [archTree, setArchTree] = useState<ArchTreeNodeOption[]>([])

  const [systemUsers, setSystemUsers] = useState<SystemUserOption[]>([])
  const [systemDepartments, setSystemDepartments] = useState<Department[]>([])
  const [systemProducts, setSystemProducts] = useState<SystemProductOption[]>([])
  const [systemSubsystems, setSystemSubsystems] = useState<SystemSubsystemOption[]>([])
  const [exemptRepoTags, setExemptRepoTags] = useState<string[]>([...STANDARD_EXEMPT_TAGS])

  const [repoSearchQuery, setRepoSearchQuery] = useState('')
  const [filterProductID, setFilterProductID] = useState<string>('')
  const [filterSubsystemID, setFilterSubsystemID] = useState<string>('')
  const [groupSearchQuery, setGroupSearchQuery] = useState('')
  const [showHidden, setShowHidden] = useState(false)
  const [showArchived, setShowArchived] = useState(false)
  const [expandedGroups, setExpandedGroups] = useState<Record<number, boolean>>({})

  const [searchParams, setSearchParams] = useSearchParams()
  const filterComplianceGrade = searchParams.get('compliance_grade') || ''
  const filterFailedKey = searchParams.get('compliance_failed_key') || ''
  const [sortField, setSortField] = useState<RepoSortField>(null)
  const [sortOrder, setSortOrder] = useState<SortOrder>('asc')
  const { page: currentPage, pageSize, setPage: setCurrentPage } = usePagination({ defaultPageSize: 25 })
  const [hasInitialized, setHasInitialized] = useState(false)

  const deepLinkHandledRef = useRef<string | null>(null)
  const deepLinkArchiveRetryRef = useRef<number | null>(null)

  const currentUser = useMemo(
    () => getCurrentUser(token, systemUsers),
    [token, systemUsers],
  )

  const fetchSystemOptions = useCallback(() => {
    getSystemOptions({ apiBase, token })
      .then(data => {
        if (data.users && Array.isArray(data.users)) {
          setSystemUsers(
            data.users.map(u => {
              const ext = u as typeof u & { department_name?: string }
              return {
                id: u.id,
                name: u.name || u.username || '',
                username: u.username || '',
                email: u.email || '',
                employee_id: u.employee_id || undefined,
                department_id: u.department_id ?? undefined,
                department_name:
                  ext.department_name ||
                  u.dept_path ||
                  (typeof u.department === 'string' ? u.department : u.department?.name),
              }
            }),
          )
        }
        if (data.departments && Array.isArray(data.departments)) {
          setSystemDepartments(data.departments as Department[])
        }
        if (data.products && Array.isArray(data.products)) {
          setSystemProducts(
            data.products.map(p => ({ id: p.id, identifier: p.identifier || '', name: p.name })),
          )
        }
        if (data.subsystems && Array.isArray(data.subsystems)) {
          setSystemSubsystems(
            data.subsystems.map(s => ({
              id: s.id,
              name: s.name,
              identifier: s.identifier,
              parent_id: s.parent_id,
              product_name: s.product_name,
            })),
          )
        }
        if (Array.isArray(data.exempt_repo_tags) && data.exempt_repo_tags.length > 0) {
          setExemptRepoTags(
            data.exempt_repo_tags
              .map(t => (typeof t === 'string' ? t.trim() : ''))
              .filter(Boolean),
          )
        }
      })
      .catch(err => console.error('Failed to fetch system options:', err))
  }, [apiBase, token])

  const fetchGroups = useCallback(() => {
    listManagedGroups({ apiBase, token })
      .then(data => {
        setGroups(Array.isArray(data) ? data : [])
      })
      .catch(err => showToast('error', `获取 Group 失败: ${getErrorMessage(err)}`))
  }, [apiBase, token, showToast])

  const fetchLinkageSummary = useCallback(() => {
    getManagedLinkageSummary(true, { apiBase, token })
      .then(data => {
        if (data && data.items && typeof data.items === 'object') {
          setLinkageMap(data.items as Record<string, ManagedRepoLinkageItem>)
        }
      })
      .catch(err => console.error('Failed to fetch linkage summary:', err))
  }, [apiBase, token])

  const fetchComplianceReports = useCallback(async () => {
    try {
      const nextMap: Record<string, RepoComplianceReport> = {}
      let page = 1
      const pageSize = 100
      while (page <= 20) {
        const res = await listComplianceReports({ page, page_size: pageSize }, { apiBase, token })
        const items = Array.isArray(res.items) ? res.items : []
        for (const item of items) {
          nextMap[String(item.managed_repository_id)] = item
        }
        if (items.length < pageSize || Object.keys(nextMap).length >= res.total) {
          break
        }
        page += 1
      }
      setComplianceMap(nextMap)
    } catch (err) {
      console.error('Failed to fetch compliance reports:', err)
    }
  }, [apiBase, token])

  const fetchComplianceRules = useCallback(() => {
    getComplianceDefaultRules({ apiBase, token })
      .then(data => setComplianceRules(Array.isArray(data) ? data : []))
      .catch(err => console.error('Failed to fetch default compliance rules:', err))
  }, [apiBase, token])

  const updateComplianceReportInMap = useCallback((report: RepoComplianceReport) => {
    setComplianceMap(prev => ({
      ...prev,
      [String(report.managed_repository_id)]: report,
    }))
  }, [])

  const fetchRepos = useCallback(
    (groupId?: number, includeArchivedOverride?: boolean) => {
      const incArchived =
        includeArchivedOverride !== undefined ? includeArchivedOverride : showArchived
      listManagedRepos(
        { include_archived: incArchived, group_id: groupId },
        { apiBase, token },
      )
        .then(data => setRepos(Array.isArray(data) ? (data as unknown as ManagedRepository[]) : []))
        .catch(err => showToast('error', `获取 Repo 失败: ${getErrorMessage(err)}`))

      fetchLinkageSummary()
      void fetchComplianceReports()
    },
    [apiBase, token, showArchived, showToast, fetchLinkageSummary, fetchComplianceReports],
  )

  const fetchArchTree = useCallback(() => {
    getManagedRepoArchTree({ apiBase, token })
      .then(data => {
        setArchTree(Array.isArray(data) ? data : [])
      })
      .catch(err => console.error('Failed to fetch arch tree:', err))
  }, [apiBase, token])

  useEffect(() => {
    fetchGroups()
    fetchSystemOptions()
    fetchArchTree()
    fetchComplianceRules()
  }, [])

  // 监听并同步 URL group_id 参数变化到组件 State
  useEffect(() => {
    const paramGroupId = searchParams.get('group_id')

    if (paramGroupId) {
      const groupId = Number(paramGroupId)
      if (!isNaN(groupId)) {
        if (groups.length > 0) {
          const found = groups.find(g => g.id === groupId)
          if (found) {
            if (selectedGroup?.id !== found.id) {
              setSelectedGroup(found)
              fetchRepos(found.id)
              const ancestorIds = getGroupAncestorIds(found, groups)
              if (ancestorIds.length > 0) {
                setExpandedGroups(prev => mergeExpandedGroupIds(prev, ancestorIds))
              }
              if (found.is_hidden || isAnyAncestorHidden(found, groups)) {
                setShowHidden(true)
              }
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

  // 搜索词变化时重置 URL 页码为 1
  useEffect(() => {
    if (searchParams.get('page') !== '1' && repoSearchQuery !== '') {
      const newParams = new URLSearchParams(searchParams)
      newParams.set('page', '1')
      setSearchParams(newParams)
    }
  }, [repoSearchQuery])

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
      onDeepLinkOpenRef.current?.(found, deepLink.tab)
      return
    }

    if (!showArchived && deepLinkArchiveRetryRef.current !== deepLink.repoId) {
      deepLinkArchiveRetryRef.current = deepLink.repoId
      setShowArchived(true)
      fetchRepos(undefined, true)
    }
  }, [searchParams, repos, showArchived, fetchRepos, onDeepLinkOpenRef])

  const clearDeepLinkParams = useCallback(() => {
    if (searchParams.has('repo_id') || searchParams.has('tab')) {
      const next = new URLSearchParams(searchParams)
      next.delete('repo_id')
      next.delete('tab')
      setSearchParams(next, { replace: true })
      deepLinkHandledRef.current = null
      deepLinkArchiveRetryRef.current = null
    }
  }, [searchParams, setSearchParams])

  const handleComplianceFilterChange = useCallback(
    (grade: string, failedKey: string) => {
      const next = new URLSearchParams(searchParams)
      if (grade) {
        next.set('compliance_grade', grade)
      } else {
        next.delete('compliance_grade')
      }
      if (failedKey) {
        next.set('compliance_failed_key', failedKey)
      } else {
        next.delete('compliance_failed_key')
      }
      next.set('page', '1')
      setSearchParams(next)
    },
    [searchParams, setSearchParams],
  )

  const handleGroupSelect = useCallback(
    (group: ManagedGroup | null) => {
      const newParams = new URLSearchParams(searchParams)
      if (group) {
        newParams.set('group_id', group.id.toString())
      } else {
        newParams.delete('group_id')
      }
      newParams.set('page', '1')
      setSearchParams(newParams)
    },
    [searchParams, setSearchParams],
  )

  const handleSort = useCallback(
    (field: 'name' | 'branch_count' | 'last_commit_time') => {
      if (sortField === field) {
        setSortOrder(prev => (prev === 'asc' ? 'desc' : 'asc'))
      } else {
        setSortField(field)
        setSortOrder('asc')
      }
      setCurrentPage(1)
    },
    [sortField, setCurrentPage],
  )

  const isGroupVisible = useCallback(
    (g: ManagedGroup) => {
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
    },
    [groups, expandedGroups],
  )

  const toggleGroupExpand = useCallback((groupId: number, e: React.MouseEvent) => {
    e.stopPropagation()
    setExpandedGroups(prev => ({
      ...prev,
      [groupId]: !prev[groupId],
    }))
  }, [])

  const filteredGroups = useMemo(
    () =>
      sortGroupsAsTree(
        groups.filter(
          g =>
            g.name.toLowerCase().includes(groupSearchQuery.toLowerCase()) ||
            g.full_path.toLowerCase().includes(groupSearchQuery.toLowerCase()) ||
            g.id.toString().includes(groupSearchQuery),
        ),
      ),
    [groups, groupSearchQuery],
  )

  const visibleGroups = useMemo(
    () =>
      filteredGroups.filter(g => {
        if (!isGroupVisible(g)) return false
        if (!showHidden && (g.is_hidden || isAnyAncestorHidden(g, groups))) {
          return false
        }
        return true
      }),
    [filteredGroups, isGroupVisible, showHidden, groups],
  )

  const linkageStats = useMemo(
    () => computeManagedRepoLinkageStats(repos, linkageMap, exemptRepoTags),
    [repos, linkageMap, exemptRepoTags],
  )

  const filteredRepos = useMemo(
    () =>
      repos.filter(r => {
        if (!matchesLinkageFilter(r, linkageMap[String(r.id)], linkageFilter, exemptRepoTags)) {
          return false
        }
        if (
          !matchesComplianceFilter(
            complianceMap[String(r.id)],
            filterComplianceGrade,
            filterFailedKey,
          )
        ) {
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
      }),
    [
      repos,
      linkageMap,
      linkageFilter,
      complianceMap,
      filterComplianceGrade,
      filterFailedKey,
      filterSubsystemID,
      filterProductID,
      systemSubsystems,
      repoSearchQuery,
      exemptRepoTags,
    ],
  )

  const sortedRepos = useMemo(
    () =>
      [...filteredRepos].sort((a, b) => {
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
      }),
    [filteredRepos, sortField, sortOrder],
  )

  const totalItems = sortedRepos.length
  const paginatedRepos = useMemo(
    () => sortedRepos.slice((currentPage - 1) * pageSize, currentPage * pageSize),
    [sortedRepos, currentPage, pageSize],
  )

  return {
    groups,
    setGroups,
    repos,
    selectedGroup,
    setSelectedGroup,
    linkageMap,
    linkageFilter,
    setLinkageFilter,
    linkageStats,
    complianceMap,
    complianceRules,
    filterComplianceGrade,
    filterFailedKey,
    handleComplianceFilterChange,
    updateComplianceReportInMap,
    archTree,
    systemUsers,
    systemDepartments,
    systemProducts,
    systemSubsystems,
    exemptRepoTags,
    currentUser,
    repoSearchQuery,
    setRepoSearchQuery,
    filterProductID,
    setFilterProductID,
    filterSubsystemID,
    setFilterSubsystemID,
    groupSearchQuery,
    setGroupSearchQuery,
    showHidden,
    setShowHidden,
    showArchived,
    setShowArchived,
    expandedGroups,
    toggleGroupExpand,
    visibleGroups,
    sortField,
    sortOrder,
    handleSort,
    currentPage,
    pageSize,
    setCurrentPage,
    totalItems,
    paginatedRepos,
    fetchGroups,
    fetchRepos,
    fetchLinkageSummary,
    fetchArchTree,
    handleGroupSelect,
    clearDeepLinkParams,
  }
}
