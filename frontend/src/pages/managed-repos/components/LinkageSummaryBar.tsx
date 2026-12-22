import React from 'react'
import type { LinkageFilterKey, ManagedRepoLinkageStats } from '../../../utils/managedRepoLinkage'

export interface LinkageSummaryBarProps {
  linkageStats: ManagedRepoLinkageStats
  linkageFilter: LinkageFilterKey
  onSelectFilter: (key: LinkageFilterKey) => void
}

interface ChipDef {
  key: LinkageFilterKey
  label: string
  count: number
  variant: '' | 'success' | 'info' | 'danger' | 'warning'
}

export const LinkageSummaryBar: React.FC<LinkageSummaryBarProps> = ({
  linkageStats,
  linkageFilter,
  onSelectFilter,
}) => {
  const groups: ChipDef[][] = [
    [{ key: 'all', label: '全部', count: linkageStats.total, variant: '' }],
    [
      { key: 'linked_bench', label: '已纳管 Bench', count: linkageStats.linked_bench, variant: 'success' },
      { key: 'unlinked_bench', label: '未纳管', count: linkageStats.unlinked_bench, variant: '' },
    ],
    [
      { key: 'linked_arch', label: '已绑架构', count: linkageStats.linked_arch, variant: 'success' },
      { key: 'exempt_arch', label: '已豁免', count: linkageStats.exempt_arch, variant: 'info' },
      { key: 'unlinked_arch', label: '未关联架构', count: linkageStats.unlinked_arch, variant: '' },
    ],
    [
      { key: 'sync_failed', label: '同步失败', count: linkageStats.sync_failed, variant: 'danger' },
      { key: 'archived_warning', label: '归档预警', count: linkageStats.archived_still_active, variant: 'warning' },
    ],
  ]

  return (
    <div className="code-mrepo-kpi-bar" role="tablist" aria-label="代码仓状态筛选">
      {groups.map((group, groupIdx) => (
        <React.Fragment key={groupIdx}>
          {groupIdx > 0 && <span className="code-mrepo-kpi-divider" aria-hidden="true" />}
          <div className="code-mrepo-kpi-group">
            {group.map(chip => {
              const isActive = linkageFilter === chip.key
              const variantClass = chip.variant ? ` code-mrepo-kpi-chip--${chip.variant}` : ''
              const isZeroMuted = chip.key !== 'all' && chip.count === 0 && !isActive
              const showDot = Boolean(chip.variant) && chip.count > 0

              return (
                <button
                  key={chip.key}
                  type="button"
                  role="tab"
                  aria-selected={isActive}
                  onClick={() => onSelectFilter(chip.key)}
                  className={`code-mrepo-kpi-chip${variantClass}${isActive ? ' code-mrepo-kpi-chip--active' : ''}${isZeroMuted ? ' code-mrepo-kpi-chip--zero' : ''}`}
                >
                  {showDot && (
                    <span
                      className={`code-mrepo-kpi-dot code-mrepo-kpi-dot--${chip.variant}`}
                      aria-hidden="true"
                    />
                  )}
                  <span>{chip.label}</span>
                  <span className="code-mrepo-kpi-count">{chip.count}</span>
                </button>
              )
            })}
          </div>
        </React.Fragment>
      ))}
    </div>
  )
}
