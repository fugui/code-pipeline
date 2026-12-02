import React from 'react'
import { ChevronDown, ChevronRight, Folder, FolderPlus, Search } from 'lucide-react'
import { isAnyAncestorHidden, type ManagedGroup } from '../types'

export interface GroupTreeSidebarProps {
  isAdmin: boolean
  groups: ManagedGroup[]
  visibleGroups: ManagedGroup[]
  selectedGroup: ManagedGroup | null
  groupSearchQuery: string
  showHidden: boolean
  expandedGroups: Record<number, boolean>
  onShowHiddenChange: (checked: boolean) => void
  onOpenCreateGroup: () => void
  onGroupSearchChange: (value: string) => void
  onGroupSelect: (group: ManagedGroup | null) => void
  onToggleGroupExpand: (groupId: number, e: React.MouseEvent) => void
}

export const GroupTreeSidebar: React.FC<GroupTreeSidebarProps> = ({
  isAdmin,
  groups,
  visibleGroups,
  selectedGroup,
  groupSearchQuery,
  showHidden,
  expandedGroups,
  onShowHiddenChange,
  onOpenCreateGroup,
  onGroupSearchChange,
  onGroupSelect,
  onToggleGroupExpand,
}) => {
  return (
    <div className="code-card flex-col code-mrepo-sidebar">
      <div className="flex-between code-mrepo-sidebar-header">
        <h3 className="text-primary code-mrepo-sidebar-title">Groups</h3>
        <div className="flex-center gap-xs">
          <input
            type="checkbox"
            id="checkbox-show-hidden"
            checked={showHidden}
            onChange={(e) => onShowHiddenChange(e.target.checked)}
            className="code-mrepo-checkbox-sm"
            title="显示已隐藏嵌套组"
          />
          {isAdmin && (
            <button
              type="button"
              onClick={onOpenCreateGroup}
              className="btn btn-secondary btn-small code-mrepo-compact-btn"
              title="引入远程托管平台上的顶层根组"
            >
              <FolderPlus size={14} /> 引入根组
            </button>
          )}
        </div>
      </div>

      <div className="code-mrepo-search-wrap">
        <Search size={14} className="text-secondary code-mrepo-search-icon" />
        <input
          type="text"
          placeholder="搜索组..."
          value={groupSearchQuery}
          onChange={(e) => onGroupSearchChange(e.target.value)}
          className="code-input w-full code-mrepo-search-input"
        />
      </div>

      <div className="flex-1 overflow-y-auto flex-col gap-xs">
        <button
          type="button"
          onClick={() => onGroupSelect(null)}
          className={`btn ${selectedGroup === null ? 'btn-primary' : 'btn-secondary'} w-full flex-center code-mrepo-group-all-btn`}
        >
          <Folder size={14} />
          <span>[全部仓库]</span>
        </button>

        {visibleGroups.map(g => {
          const isExpanded = !!expandedGroups[g.id]
          const depth = g.full_path.split('/').length - 1
          const hasChildren = groups.some(x => x.parent_id === g.id)
          const isSelfOrParentHidden = g.is_hidden || isAnyAncestorHidden(g, groups)
          const isSelected = selectedGroup?.id === g.id
          const stateClass = isSelfOrParentHidden
            ? 'code-mrepo-group-btn--hidden'
            : !g.synced_at
              ? 'code-mrepo-group-btn--unsynced'
              : ''

          return (
            <button
              type="button"
              key={g.id}
              onClick={() => onGroupSelect(g)}
              className={`btn ${isSelected ? 'btn-primary' : 'btn-secondary'} w-full flex-center code-mrepo-group-btn ${stateClass}`.trim()}
              style={{ paddingLeft: `${8 + depth * 14}px` }}
              title={
                isSelfOrParentHidden
                  ? '该组（或其父组）已被标记隐藏，默认不参与展示'
                  : g.synced_at
                    ? `已同步，最近同步时间: ${new Date(g.synced_at).toLocaleString('zh-CN', { hour12: false })}`
                    : '尚未进行同步，请点击右上角同步按钮进行同步'
              }
            >
              {hasChildren ? (
                <span
                  onClick={(e) => onToggleGroupExpand(g.id, e)}
                  className="flex-center cursor-pointer text-muted code-mrepo-group-chevron"
                >
                  {isExpanded ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                </span>
              ) : (
                <span className="code-mrepo-group-spacer" />
              )}

              <Folder size={14} />
              <span
                className={`text-truncate flex-1 code-mrepo-group-name ${isSelfOrParentHidden ? 'code-mrepo-group-name--hidden' : ''}`.trim()}
              >
                {g.name}
                {isSelfOrParentHidden ? (
                  <span className="text-secondary code-mrepo-group-tag">(已隐藏)</span>
                ) : (
                  !g.synced_at && (
                    <span className="text-secondary code-mrepo-group-tag">(未同步)</span>
                  )
                )}
              </span>
            </button>
          )
        })}
      </div>
    </div>
  )
}
