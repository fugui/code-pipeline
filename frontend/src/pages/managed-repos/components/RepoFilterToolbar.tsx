import React from 'react'
import { AlertTriangle, CheckCircle2, Edit3, Search } from 'lucide-react'
import type { SystemProductOption, SystemSubsystemOption } from '../types'

export interface RepoFilterToolbarProps {
  isAdmin: boolean
  filterProductID: string
  filterSubsystemID: string
  showArchived: boolean
  repoSearchQuery: string
  systemProducts: SystemProductOption[]
  systemSubsystems: SystemSubsystemOption[]
  selectedRepoIds: number[]
  isBatchProcessing: boolean
  summaryBar?: React.ReactNode
  onProductFilterChange: (value: string) => void
  onSubsystemFilterChange: (value: string) => void
  onShowArchivedChange: (checked: boolean) => void
  onRepoSearchChange: (value: string) => void
  onBatchOnboard: () => void
  onBatchOffboard: () => void
  onOpenBatchEdit: () => void
  onClearSelection: () => void
}

export const RepoFilterToolbar: React.FC<RepoFilterToolbarProps> = ({
  isAdmin,
  filterProductID,
  filterSubsystemID,
  showArchived,
  repoSearchQuery,
  systemProducts,
  systemSubsystems,
  selectedRepoIds,
  isBatchProcessing,
  summaryBar,
  onProductFilterChange,
  onSubsystemFilterChange,
  onShowArchivedChange,
  onRepoSearchChange,
  onBatchOnboard,
  onBatchOffboard,
  onOpenBatchEdit,
  onClearSelection,
}) => {
  return (
    <>
      <div className="flex-between code-mrepo-filter-bar">
        <h3 className="text-primary code-mrepo-section-title">被管仓明细</h3>
        <div className="flex-center gap-md code-mrepo-filter-controls">
          <select
            value={filterProductID}
            onChange={(e) => onProductFilterChange(e.target.value)}
            className="code-input code-mrepo-filter-select"
            aria-label="按产品筛选"
          >
            <option value="">全部产品/系统</option>
            {systemProducts.map(p => (
              <option key={p.id} value={String(p.id)}>
                {p.name}
              </option>
            ))}
          </select>

          <select
            value={filterSubsystemID}
            onChange={(e) => onSubsystemFilterChange(e.target.value)}
            className="code-input code-mrepo-filter-select--wide"
            aria-label="按子系统筛选"
          >
            <option value="">全部子系统</option>
            {systemSubsystems
              .filter(s => !filterProductID || String(s.parent_id ?? '') === filterProductID)
              .map(s => {
                const display =
                  !filterProductID && systemProducts.length > 1 && s.product_name
                    ? `[${s.product_name}] ${s.name}`
                    : s.name
                return (
                  <option key={s.id} value={String(s.id)}>
                    {display}
                  </option>
                )
              })}
          </select>

          <label className="flex-center cursor-pointer text-secondary code-mrepo-archive-toggle">
            <input
              type="checkbox"
              checked={showArchived}
              onChange={(e) => onShowArchivedChange(e.target.checked)}
            />
            显示已归档代码仓
          </label>

          <div className="code-mrepo-search-wrap--inline">
            <Search size={14} className="text-secondary code-mrepo-search-icon" />
            <input
              type="text"
              placeholder="检索仓库名称或 SSHURL..."
              value={repoSearchQuery}
              onChange={(e) => onRepoSearchChange(e.target.value)}
              className="code-input w-full code-mrepo-search-input"
            />
          </div>
        </div>
      </div>

      {summaryBar}

      {isAdmin && selectedRepoIds.length > 0 && (
        <div className="code-mrepo-batch-bar">
          <div className="code-mrepo-batch-label">
            已勾选 <span className="code-mrepo-batch-count">{selectedRepoIds.length}</span> 个代码仓
          </div>
          <div className="code-mrepo-batch-actions">
            <button
              type="button"
              disabled={isBatchProcessing}
              onClick={onBatchOnboard}
              className="btn btn-primary btn-small"
            >
              <CheckCircle2 size={13} /> 批量纳管至 Bench
            </button>
            <button
              type="button"
              disabled={isBatchProcessing}
              onClick={onBatchOffboard}
              className="btn btn-secondary btn-small"
            >
              <AlertTriangle size={13} /> 批量取消纳管
            </button>
            <button
              type="button"
              disabled={isBatchProcessing}
              onClick={onOpenBatchEdit}
              className="btn btn-secondary btn-small"
            >
              <Edit3 size={13} /> 批量编辑元数据
            </button>
            <button
              type="button"
              onClick={onClearSelection}
              className="btn btn-secondary btn-small"
            >
              清空选择
            </button>
          </div>
        </div>
      )}
    </>
  )
}
