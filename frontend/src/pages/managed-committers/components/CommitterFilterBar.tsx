import React from 'react'
import { DepartmentTreeSelect, type Department as CommonDepartment } from '@code/common'
import { RefreshCw, Search, X } from 'lucide-react'

export interface CommitterFilterBarProps {
  loading: boolean
  searchQuery: string
  statusFilter: string
  positionTypeFilter: string
  departmentFilter: number | null
  positionTypes: string[]
  departments: CommonDepartment[]
  hasActiveFilters: boolean
  onRefresh: () => void
  onResetFilters: () => void
  onSearchChange: (value: string) => void
  onStatusChange: (value: string) => void
  onPositionTypeChange: (value: string) => void
  onDepartmentChange: (value: number | null) => void
}

export const CommitterFilterBar: React.FC<CommitterFilterBarProps> = ({
  loading,
  searchQuery,
  statusFilter,
  positionTypeFilter,
  departmentFilter,
  positionTypes,
  departments,
  hasActiveFilters,
  onRefresh,
  onResetFilters,
  onSearchChange,
  onStatusChange,
  onPositionTypeChange,
  onDepartmentChange,
}) => {
  return (
    <div className="code-committers-filters">
      <div className="code-committers-search-wrap">
        <Search size={16} className="code-committers-search-icon" />
        <input
          type="text"
          className="input code-committers-search-input"
          placeholder="搜索账号 ID / 角色..."
          value={searchQuery}
          onChange={(e) => onSearchChange(e.target.value)}
        />
      </div>
      <select
        className="input code-committers-select--status"
        value={statusFilter}
        onChange={(e) => onStatusChange(e.target.value)}
      >
        <option value="all">全部状态</option>
        <option value="active">在任</option>
        <option value="deactive">已免职</option>
      </select>
      <select
        className="input code-committers-select--position"
        value={positionTypeFilter}
        onChange={(e) => onPositionTypeChange(e.target.value)}
      >
        <option value="all">全部岗位类型</option>
        {positionTypes.map((pt) => (
          <option key={pt} value={pt}>
            {pt}
          </option>
        ))}
      </select>
      <DepartmentTreeSelect
        departments={departments}
        value={departmentFilter}
        onChange={onDepartmentChange}
        includeUnassigned
        unassignedLabel="未分配部门"
        placeholder="全部部门"
        className="code-committers-dept-select"
      />
      {hasActiveFilters && (
        <button
          type="button"
          className="btn btn-secondary btn-small code-committers-action-btn"
          onClick={onResetFilters}
        >
          <X size={14} />
          重置筛选
        </button>
      )}
      <button
        type="button"
        className="btn btn-secondary btn-small code-committers-action-btn code-committers-refresh-btn"
        onClick={onRefresh}
        disabled={loading}
      >
        <RefreshCw size={14} className={loading ? 'animate-spin' : ''} />
        刷新
      </button>
    </div>
  )
}
