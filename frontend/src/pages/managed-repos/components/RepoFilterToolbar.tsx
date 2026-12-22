import React, { useState } from 'react'
import { AlertTriangle, ChevronDown, ChevronUp, Edit3, RotateCcw, Search, SlidersHorizontal, X } from 'lucide-react'
import type { ComplianceRule } from '../../../types'
import type { SystemProductOption, SystemSubsystemOption } from '../types'

export interface RepoFilterToolbarProps {
  isAdmin: boolean
  totalItems: number
  filterProductID: string
  filterSubsystemID: string
  filterComplianceGrade: string
  filterFailedKey: string
  complianceRules: ComplianceRule[]
  showArchived: boolean
  repoSearchQuery: string
  hasActiveFilters: boolean
  systemProducts: SystemProductOption[]
  systemSubsystems: SystemSubsystemOption[]
  selectedRepoIds: number[]
  isBatchProcessing: boolean
  summaryBar?: React.ReactNode
  onProductFilterChange: (value: string) => void
  onSubsystemFilterChange: (value: string) => void
  onComplianceGradeChange: (value: string) => void
  onFailedKeyChange: (value: string) => void
  onShowArchivedChange: (checked: boolean) => void
  onRepoSearchChange: (value: string) => void
  onResetFilters: () => void
  onBatchOffboard: () => void
  onOpenBatchEdit: () => void
  onClearSelection: () => void
}

export const RepoFilterToolbar: React.FC<RepoFilterToolbarProps> = ({
  isAdmin,
  totalItems,
  filterProductID,
  filterSubsystemID,
  filterComplianceGrade,
  filterFailedKey,
  complianceRules,
  showArchived,
  repoSearchQuery,
  hasActiveFilters,
  systemProducts,
  systemSubsystems,
  selectedRepoIds,
  isBatchProcessing,
  summaryBar,
  onProductFilterChange,
  onSubsystemFilterChange,
  onComplianceGradeChange,
  onFailedKeyChange,
  onShowArchivedChange,
  onRepoSearchChange,
  onResetFilters,
  onBatchOffboard,
  onOpenBatchEdit,
  onClearSelection,
}) => {
  const advancedActiveCount = (filterComplianceGrade ? 1 : 0) + (filterFailedKey ? 1 : 0)
  const [advancedOpen, setAdvancedOpen] = useState(advancedActiveCount > 0)
  const isAdvancedVisible = advancedOpen || advancedActiveCount > 0

  return (
    <>
      <div className="flex-between code-mrepo-filter-bar">
        <div className="code-mrepo-section-heading">
          <h3 className="code-mrepo-section-title">被管仓明细</h3>
          <span className="code-mrepo-section-count">共 {totalItems} 项</span>
        </div>

        <div className="code-mrepo-filter-controls">
          <div className="code-mrepo-search-wrap--inline">
            <Search size={14} className="code-mrepo-search-icon" />
            <input
              type="text"
              placeholder="检索仓库名称或 SSH URL..."
              value={repoSearchQuery}
              onChange={(e) => onRepoSearchChange(e.target.value)}
              className="code-input code-mrepo-search-input"
              aria-label="检索仓库名称或 SSH URL"
            />
            {repoSearchQuery && (
              <button
                type="button"
                onClick={() => onRepoSearchChange('')}
                className="code-mrepo-search-clear"
                aria-label="清空仓库搜索"
                title="清空搜索"
              >
                <X size={13} />
              </button>
            )}
          </div>

          <select
            value={filterProductID}
            onChange={(e) => onProductFilterChange(e.target.value)}
            className="code-select code-mrepo-filter-select"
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
            className="code-select code-mrepo-filter-select--wide"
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

          <label
            className={`code-mrepo-archive-toggle${showArchived ? ' code-mrepo-archive-toggle--active' : ''}`}
          >
            <input
              type="checkbox"
              checked={showArchived}
              onChange={(e) => onShowArchivedChange(e.target.checked)}
              className="code-mrepo-checkbox-sm"
            />
            <span>含已归档</span>
          </label>

          <button
            type="button"
            onClick={() => setAdvancedOpen(prev => !prev)}
            className={`btn btn-secondary btn-small code-mrepo-adv-toggle${advancedActiveCount > 0 ? ' code-mrepo-adv-toggle--active' : ''}`}
            aria-expanded={isAdvancedVisible}
          >
            <SlidersHorizontal size={13} />
            <span>高级筛选</span>
            {advancedActiveCount > 0 && (
              <span className="code-mrepo-filter-badge">{advancedActiveCount}</span>
            )}
            {isAdvancedVisible ? <ChevronUp size={13} /> : <ChevronDown size={13} />}
          </button>

          {hasActiveFilters && (
            <button
              type="button"
              onClick={onResetFilters}
              className="btn btn-secondary btn-small"
              title="清空所有筛选条件"
            >
              <RotateCcw size={13} /> 重置
            </button>
          )}
        </div>
      </div>

      {isAdvancedVisible && (
        <div className="code-mrepo-advanced-filters">
          <div className="code-mrepo-advanced-item">
            <span className="code-mrepo-meta-label">合规等级</span>
            <select
              value={filterComplianceGrade}
              onChange={(e) => onComplianceGradeChange(e.target.value)}
              className="code-select code-mrepo-filter-select"
              aria-label="按合规等级筛选"
            >
              <option value="">全部合规等级</option>
              <option value="A">A 级 (≥90分)</option>
              <option value="B">B 级 (70-89分)</option>
              <option value="C">C 级 (50-69分)</option>
              <option value="D">D 级 (&lt;50分)</option>
              <option value="unaudited">未巡检</option>
            </select>
          </div>

          <div className="code-mrepo-advanced-item">
            <span className="code-mrepo-meta-label">缺失合规规则</span>
            <select
              value={filterFailedKey}
              onChange={(e) => onFailedKeyChange(e.target.value)}
              className="code-select code-mrepo-filter-select--wide"
              aria-label="按缺失合规规则筛选"
            >
              <option value="">全部缺失规则</option>
              {complianceRules.map(rule => (
                <option key={rule.check_key} value={rule.check_key}>
                  缺失：{rule.label}
                </option>
              ))}
            </select>
          </div>

          {advancedActiveCount > 0 && (
            <button
              type="button"
              onClick={() => {
                onComplianceGradeChange('')
                onFailedKeyChange('')
              }}
              className="btn btn-secondary btn-small"
            >
              清空合规筛选
            </button>
          )}
        </div>
      )}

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
