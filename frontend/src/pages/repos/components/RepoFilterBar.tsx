import React from 'react'
import { RefreshCw, Search } from 'lucide-react'
import type { FilterOptions } from '../types'

interface RepoFilterBarProps {
  filterOpts: FilterOptions
  productId: string
  subsystemId: string
  serviceGroup: string
  ownerName: string
  hasScheme: string
  search: string
  total?: number
  onProductChange: (value: string) => void
  onSubsystemChange: (value: string) => void
  onServiceGroupChange: (value: string) => void
  onOwnerChange: (value: string) => void
  onHasSchemeChange: (value: string) => void
  onSearchChange: (value: string) => void
  onRefresh: () => void
}

export const RepoFilterBar: React.FC<RepoFilterBarProps> = ({
  filterOpts,
  productId,
  subsystemId,
  serviceGroup,
  ownerName,
  hasScheme,
  search,
  total,
  onProductChange,
  onSubsystemChange,
  onServiceGroupChange,
  onOwnerChange,
  onHasSchemeChange,
  onSearchChange,
  onRefresh,
}) => {
  const hasSubsystems = Boolean(filterOpts.subsystems && filterOpts.subsystems.length > 0)
  const hasMultipleProducts = (filterOpts.products?.length ?? 0) > 1

  return (
    <div className="glass-card code-repos-filter-bar">
      <div className="code-repos-filter-field">
        <select
          className="code-repos-select"
          value={productId}
          onChange={e => onProductChange(e.target.value)}
        >
          <option value="">全部产品/系统</option>
          {(filterOpts.products || []).map(p => (
            <option key={p.id} value={String(p.id)}>
              {p.name}
            </option>
          ))}
        </select>
      </div>

      <div className="code-repos-filter-field">
        {hasSubsystems ? (
          <select
            className="code-repos-select"
            value={subsystemId}
            onChange={e => onSubsystemChange(e.target.value)}
          >
            <option value="">全部子系统</option>
            {(filterOpts.subsystems || [])
              .filter(s => !productId || String(s.parent_id ?? '') === productId)
              .map(s => {
                const display =
                  !productId && hasMultipleProducts && s.product_name
                    ? `[${s.product_name}] ${s.name}`
                    : s.name
                return (
                  <option key={s.id} value={String(s.id)}>
                    {display}
                  </option>
                )
              })}
          </select>
        ) : (
          <select
            className="code-repos-select"
            value={serviceGroup}
            onChange={e => onServiceGroupChange(e.target.value)}
          >
            <option value="">全部子系统</option>
            {(filterOpts.service_groups || []).map(g => (
              <option key={g} value={g}>
                {g}
              </option>
            ))}
          </select>
        )}
      </div>

      <div>
        <select
          className="code-repos-select"
          value={ownerName}
          onChange={e => onOwnerChange(e.target.value)}
        >
          <option value="">全部负责人</option>
          {(filterOpts.owner_names || []).map(o => (
            <option key={o} value={o}>
              {o}
            </option>
          ))}
        </select>
      </div>

      <div>
        <select
          className="code-repos-select"
          value={hasScheme}
          onChange={e => onHasSchemeChange(e.target.value)}
        >
          <option value="all">全部状态</option>
          <option value="yes">已配置方案</option>
          <option value="no">未配置方案</option>
        </select>
      </div>

      <div className="code-repos-search-wrap">
        <Search size={14} className="code-repos-search-icon" />
        <input
          type="text"
          className="code-repos-search-input"
          placeholder="搜索仓库名、子系统或负责人..."
          value={search}
          onChange={e => onSearchChange(e.target.value)}
        />
      </div>

      <button
        className="btn btn-secondary code-repos-refresh-btn"
        onClick={onRefresh}
        title="刷新"
      >
        <RefreshCw size={13} />
      </button>

      <span className="code-repos-total">
        共 <strong className="code-repos-total-num">{total ?? '-'}</strong> 个仓库
      </span>
    </div>
  )
}
