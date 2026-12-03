import React, { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Pagination, usePagination, useToast } from '@code/common'
import { Loader2 } from 'lucide-react'
import type { ExecutionScheme } from '../../types'
import {
  getErrorMessage,
  getRepoFilterOptions,
  listExecutionSchemes,
  listRepos,
  runExecutionScheme,
} from '../../api'
import type { FilterOptions, PagedResult, Repo, ReposProps } from './types'
import { RepoFilterBar } from './components/RepoFilterBar'
import { RepoRowSchemes } from './components/RepoRowSchemes'
import './Repos.css'

const PAGE_SIZE = 25

export const ReposPage: React.FC<ReposProps> = ({
  isAdmin = true,
  onAddScheme,
  onEditScheme,
  onDeleteScheme,
  token,
  apiBase,
  schemeUpdateKey = 0,
}) => {
  const { showToast } = useToast()
  const [searchParams, setSearchParams] = useSearchParams()

  const [search, setSearch] = useState(() => searchParams.get('search') || '')

  const productId = searchParams.get('product_id') || ''
  const subsystemId = searchParams.get('subsystem_id') || ''
  const serviceGroup = searchParams.get('service_group') || ''
  const ownerName = searchParams.get('owner_name') || ''
  const hasScheme = searchParams.get('has_scheme') || 'all'
  const { page, pageSize } = usePagination({ defaultPageSize: PAGE_SIZE })

  useEffect(() => {
    setSearch(searchParams.get('search') || '')
  }, [searchParams])

  const updateQueryParams = (newParams: Record<string, string | number>) => {
    setSearchParams(prev => {
      const next = new URLSearchParams(prev)
      Object.entries(newParams).forEach(([key, val]) => {
        if (val === '' || val === undefined || val === null) {
          next.delete(key)
        } else {
          next.set(key, String(val))
        }
      })
      return next
    })
  }

  const [result, setResult] = useState<PagedResult | null>(null)
  const [loading, setLoading] = useState(false)
  const [filterOpts, setFilterOpts] = useState<FilterOptions>({
    service_groups: [],
    owner_names: [],
    products: [],
    subsystems: [],
  })

  const [expandedIds, setExpandedIds] = useState<Set<number>>(new Set())
  const [repoSchemes, setRepoSchemes] = useState<Record<number, ExecutionScheme[]>>({})
  const [schemesLoading, setSchemesLoading] = useState<Record<number, boolean>>({})
  const [runningSchemes, setRunningSchemes] = useState<Record<number, boolean>>({})

  const handleRunScheme = (schemeId: number) => {
    if (runningSchemes[schemeId]) return
    setRunningSchemes(prev => ({ ...prev, [schemeId]: true }))

    runExecutionScheme(schemeId, { apiBase, token })
      .then(data => {
        const jobId =
          typeof data?.job_id === 'string' || typeof data?.job_id === 'number' ? data.job_id : ''
        const msg = jobId
          ? `流水线启动成功！任务 ID: ${jobId}`
          : data?.message || '流水线启动成功！'
        showToast(msg, 'success')
      })
      .catch(err => {
        showToast(getErrorMessage(err, '启动流水线失败，网络错误'), 'error')
      })
      .finally(() => {
        setRunningSchemes(prev => ({ ...prev, [schemeId]: false }))
      })
  }

  const searchTimer = useRef<ReturnType<typeof setTimeout> | null>(null)

  useEffect(() => {
    return () => {
      if (searchTimer.current) clearTimeout(searchTimer.current)
    }
  }, [])

  useEffect(() => {
    if (!token) return
    getRepoFilterOptions({ apiBase, token })
      .then(data => {
        if (
          data &&
          (Array.isArray(data.service_groups) ||
            Array.isArray(data.owner_names) ||
            Array.isArray(data.products) ||
            Array.isArray(data.subsystems))
        ) {
          setFilterOpts({
            service_groups: Array.isArray(data.service_groups) ? data.service_groups : [],
            owner_names: Array.isArray(data.owner_names) ? data.owner_names : [],
            products: Array.isArray(data.products)
              ? data.products.map(p => ({ id: p.id, identifier: p.identifier || '', name: p.name }))
              : [],
            subsystems: Array.isArray(data.subsystems)
              ? data.subsystems.map(s => ({
                  id: s.id,
                  parent_id: s.parent_id,
                  identifier: s.identifier || '',
                  name: s.name,
                  product_name: s.product_name,
                }))
              : [],
          })
        }
      })
      .catch(err => console.error('fetch filter options failed', err))
  }, [token, apiBase])

  const fetchRepos = useCallback(() => {
    if (!token) return
    setLoading(true)
    const finalSearch = searchParams.get('search') || ''
    listRepos<Repo>(
      {
        page,
        page_size: pageSize,
        pageSize,
        search: finalSearch,
        product_id: productId,
        subsystem_id: subsystemId,
        service_group: subsystemId ? '' : serviceGroup,
        owner_name: ownerName,
        has_scheme: hasScheme,
      },
      { apiBase, token },
    )
      .then(data => {
        if (data && Array.isArray(data.items)) {
          setResult({
            items: data.items,
            total: data.total || 0,
            page: data.page || page,
            page_size: data.page_size || pageSize,
          })
        } else {
          setResult({ items: [], total: 0, page: 1, page_size: PAGE_SIZE })
        }
      })
      .catch(err => {
        console.error('fetch repos failed', err)
        setResult({ items: [], total: 0, page: 1, page_size: PAGE_SIZE })
      })
      .finally(() => setLoading(false))
  }, [
    token,
    apiBase,
    page,
    pageSize,
    searchParams,
    productId,
    subsystemId,
    serviceGroup,
    ownerName,
    hasScheme,
  ])

  useEffect(() => {
    fetchRepos()
  }, [fetchRepos])

  const resetAndFilter = (key: string) => (v: string) => {
    updateQueryParams({ [key]: v, page: 1 })
  }

  const handleSearchChange = (v: string) => {
    setSearch(v)
    if (searchTimer.current) clearTimeout(searchTimer.current)
    searchTimer.current = setTimeout(() => {
      updateQueryParams({ search: v, page: 1 })
    }, 400)
  }

  const fetchSchemesForRepo = useCallback(
    (repoId: number) => {
      if (!token) return
      setSchemesLoading(prev => ({ ...prev, [repoId]: true }))
      listExecutionSchemes({ repository_id: repoId }, { apiBase, token })
        .then((data: ExecutionScheme[]) =>
          setRepoSchemes(prev => ({ ...prev, [repoId]: data || [] })),
        )
        .catch(err => console.error(`fetch schemes for repo ${repoId} failed`, err))
        .finally(() => setSchemesLoading(prev => ({ ...prev, [repoId]: false })))
    },
    [token, apiBase],
  )

  useEffect(() => {
    if (schemeUpdateKey === 0) return
    fetchRepos()
    expandedIds.forEach(id => fetchSchemesForRepo(id))
  }, [schemeUpdateKey])

  const toggleExpand = (repoId: number) => {
    const next = new Set(expandedIds)
    if (next.has(repoId)) {
      next.delete(repoId)
    } else {
      next.add(repoId)
      if (!repoSchemes[repoId]) {
        fetchSchemesForRepo(repoId)
      }
    }
    setExpandedIds(next)
  }

  return (
    <div className="animate-fade-in code-page">
      <div className="code-page-header">
        <h2 className="code-repos-title">流水线配置</h2>
        <p className="code-repos-subtitle">
          完整浏览全量代码仓，按部门、子系统、责任人过滤，并在线管理各仓库的流水线执行方案。
        </p>
      </div>

      <RepoFilterBar
        filterOpts={filterOpts}
        productId={productId}
        subsystemId={subsystemId}
        serviceGroup={serviceGroup}
        ownerName={ownerName}
        hasScheme={hasScheme}
        search={search}
        total={result?.total}
        onProductChange={v =>
          updateQueryParams({ product_id: v, subsystem_id: '', service_group: '', page: 1 })
        }
        onSubsystemChange={v =>
          updateQueryParams({ subsystem_id: v, service_group: '', page: 1 })
        }
        onServiceGroupChange={resetAndFilter('service_group')}
        onOwnerChange={resetAndFilter('owner_name')}
        onHasSchemeChange={resetAndFilter('has_scheme')}
        onSearchChange={handleSearchChange}
        onRefresh={() => {
          fetchRepos()
          expandedIds.forEach(id => fetchSchemesForRepo(id))
        }}
      />

      <div className="glass-card code-page-main-card code-repos-table-card">
        <div className="code-table-wrap code-table-wrap--borderless">
          <table className="code-repos-table">
            <thead>
              <tr className="code-repos-thead-row">
                <th className="code-repos-th code-repos-th--expand"></th>
                <th className="code-repos-th">代码仓名称</th>
                <th className="code-repos-th code-repos-th--subsystem">子系统</th>
                <th className="code-repos-th code-repos-th--owner">负责人</th>
                <th className="code-repos-th code-repos-th--schemes">执行方案</th>
                <th className="code-repos-th code-repos-th--actions">操作</th>
              </tr>
            </thead>
            <tbody>
              {loading && !result?.items?.length ? (
                <tr>
                  <td colSpan={6} className="code-repos-empty-cell">
                    <Loader2 size={20} className="code-repos-spin code-repos-spin--block" />
                    加载中...
                  </td>
                </tr>
              ) : result?.items?.length === 0 ? (
                <tr>
                  <td colSpan={6} className="code-repos-empty-cell">
                    无匹配的代码仓数据
                  </td>
                </tr>
              ) : (
                result?.items?.map(repo => (
                  <RepoRowSchemes
                    key={repo.id}
                    isAdmin={isAdmin}
                    repo={repo}
                    isExpanded={expandedIds.has(repo.id)}
                    schemes={repoSchemes[repo.id] !== undefined ? repoSchemes[repo.id] : repo.schemes}
                    schemesLoading={!!schemesLoading[repo.id]}
                    onToggle={() => toggleExpand(repo.id)}
                    onAddScheme={() =>
                      onAddScheme({
                        ...repo,
                        schemes:
                          repoSchemes[repo.id] !== undefined ? repoSchemes[repo.id] : repo.schemes,
                      })
                    }
                    onEditScheme={onEditScheme}
                    onDeleteScheme={onDeleteScheme}
                    onRunScheme={handleRunScheme}
                    runningSchemes={runningSchemes}
                    hasMultipleProducts={(filterOpts?.products?.length ?? 0) > 1}
                    token={token}
                    apiBase={apiBase}
                  />
                ))
              )}
            </tbody>
          </table>
        </div>

        {result && result.total > 0 && (
          <div className="code-page-pagination code-page-pagination--framed">
            <Pagination totalItems={result.total} defaultPageSize={PAGE_SIZE} />
          </div>
        )}
      </div>
    </div>
  )
}

export const Repos = ReposPage
