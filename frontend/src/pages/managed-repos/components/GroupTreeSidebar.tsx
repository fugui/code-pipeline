import React, { useEffect, useRef } from 'react'
import { ChevronDown, ChevronRight, Eye, EyeOff, Folder, FolderPlus, Layers, Search, X } from 'lucide-react'
import { isAnyAncestorHidden, type ManagedGroup } from '../types'

export interface GroupTreeSidebarProps {
  isAdmin: boolean
  groups: ManagedGroup[]
  visibleGroups: ManagedGroup[]
  selectedGroup: ManagedGroup | null
  groupSearchQuery: string
  showHidden: boolean
  expandedGroups: Record<number, boolean>
  totalAllReposCount?: number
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
  totalAllReposCount,
  onShowHiddenChange,
  onOpenCreateGroup,
  onGroupSearchChange,
  onGroupSelect,
  onToggleGroupExpand,
}) => {
  const activeItemRef = useRef<HTMLButtonElement | null>(null)
  const lastScrolledGroupIdRef = useRef<number | null>(null)

  useEffect(() => {
    const selectedId = selectedGroup?.id ?? null
    if (selectedId === null) {
      lastScrolledGroupIdRef.current = null
      return
    }
    if (lastScrolledGroupIdRef.current === selectedId) return
    if (activeItemRef.current) {
      if (typeof activeItemRef.current.scrollIntoView === 'function') {
        activeItemRef.current.scrollIntoView({ block: 'nearest' })
      }
      lastScrolledGroupIdRef.current = selectedId
    }
  }, [selectedGroup?.id, visibleGroups])

  return (
    <aside className="code-card code-split-sidebar code-mrepo-sidebar">
      <div className="flex-between code-mrepo-sidebar-header">
        <h3 className="code-mrepo-sidebar-title">代码分组</h3>
        <div className="flex-center gap-xs">
          <button
            type="button"
            onClick={() => onShowHiddenChange(!showHidden)}
            className={`code-mrepo-icon-toggle${showHidden ? ' code-mrepo-icon-toggle--active' : ''}`}
            aria-pressed={showHidden}
            aria-label={showHidden ? '隐藏已屏蔽分组' : '显示已隐藏分组'}
            title={showHidden ? '正在显示已隐藏分组，点击隐藏' : '显示已隐藏分组'}
          >
            {showHidden ? <Eye size={14} /> : <EyeOff size={14} />}
          </button>
          {isAdmin && (
            <button
              type="button"
              onClick={onOpenCreateGroup}
              className="btn btn-secondary btn-small code-mrepo-compact-btn"
              title="引入远程托管平台上的顶层根组"
            >
              <FolderPlus size={13} /> 引入根组
            </button>
          )}
        </div>
      </div>

      <div className="code-mrepo-search-wrap">
        <Search size={14} className="code-mrepo-search-icon" />
        <input
          type="text"
          placeholder="搜索分组名称或路径..."
          value={groupSearchQuery}
          onChange={(e) => onGroupSearchChange(e.target.value)}
          className="code-input w-full code-mrepo-search-input"
          aria-label="搜索分组"
        />
        {groupSearchQuery && (
          <button
            type="button"
            onClick={() => onGroupSearchChange('')}
            className="code-mrepo-search-clear"
            aria-label="清空分组搜索"
            title="清空搜索"
          >
            <X size={13} />
          </button>
        )}
      </div>

      <div className="flex-1 overflow-y-auto code-mrepo-tree-list">
        <button
          type="button"
          onClick={() => onGroupSelect(null)}
          className={`code-mrepo-tree-item code-mrepo-tree-item--all${selectedGroup === null ? ' code-mrepo-tree-item--active' : ''}`}
        >
          <Layers size={14} className="code-mrepo-tree-icon" />
          <span className="flex-1 text-truncate code-mrepo-group-name">全部仓库</span>
          {selectedGroup === null && typeof totalAllReposCount === 'number' && (
            <span className="code-mrepo-tree-count">{totalAllReposCount}</span>
          )}
        </button>

        {visibleGroups.length === 0 ? (
          <div className="code-mrepo-sidebar-empty">
            {groups.length === 0
              ? '尚未引入分组，点击上方「引入根组」同步远程托管平台'
              : '未找到匹配的分组'}
          </div>
        ) : (
          visibleGroups.map(g => {
            const isExpanded = !!expandedGroups[g.id]
            const depth = g.full_path.split('/').length - 1
            const hasChildren = groups.some(x => x.parent_id === g.id)
            const isSelfOrParentHidden = g.is_hidden || isAnyAncestorHidden(g, groups)
            const isSelected = selectedGroup?.id === g.id
            const stateClass = isSelfOrParentHidden
              ? ' code-mrepo-tree-item--hidden'
              : !g.synced_at
                ? ' code-mrepo-tree-item--unsynced'
                : ''

            return (
              <button
                type="button"
                key={g.id}
                ref={isSelected ? activeItemRef : undefined}
                onClick={() => onGroupSelect(g)}
                className={`code-mrepo-tree-item${isSelected ? ' code-mrepo-tree-item--active' : ''}${stateClass}`}
                style={{ paddingLeft: `${10 + depth * 14}px` }}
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
                    className="flex-center cursor-pointer code-mrepo-group-chevron"
                  >
                    {isExpanded ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                  </span>
                ) : (
                  <span className="code-mrepo-group-spacer" />
                )}

                <Folder size={14} className="code-mrepo-tree-icon" />
                <span
                  className={`text-truncate flex-1 code-mrepo-group-name${isSelfOrParentHidden ? ' code-mrepo-group-name--hidden' : ''}`}
                >
                  {g.name}
                  {isSelfOrParentHidden ? (
                    <span className="code-mrepo-group-tag">(已隐藏)</span>
                  ) : (
                    !g.synced_at && (
                      <span className="code-mrepo-group-tag">(未同步)</span>
                    )
                  )}
                </span>
              </button>
            )
          })
        )}
      </div>
    </aside>
  )
}
