import React, { useMemo, useRef, useState } from 'react'
import { useOutsideClick } from '@code/common'
import { ChevronDown, X } from 'lucide-react'
import type { ArchTreeNodeOption } from '../../../types'
import {
  buildSelectableArchParentTree,
  filterArchParentTreeByKeyword,
} from '../../../utils/approvalHelpers'

export interface ArchTreeSelectProps {
  archTree: ArchTreeNodeOption[]
  value: number | null
  onChange: (parentId: number | null, node?: ArchTreeNodeOption | null) => void
  placeholder?: string
  allowClear?: boolean
  disabled?: boolean
}

function getArchTypeLabel(type: string): string {
  switch (type) {
    case 'product':
      return '产品'
    case 'subsystem':
      return '子系统'
    case 'group':
      return '功能组'
    default:
      return type
  }
}

export const ArchTreeSelect: React.FC<ArchTreeSelectProps> = ({
  archTree,
  value,
  onChange,
  placeholder = '请选择父级架构元素（子系统 / 功能组）...',
  allowClear = true,
  disabled = false,
}) => {
  const [open, setOpen] = useState(false)
  const [keyword, setKeyword] = useState('')
  const containerRef = useRef<HTMLDivElement>(null)

  useOutsideClick(containerRef, () => setOpen(false))

  const flatItems = useMemo(() => buildSelectableArchParentTree(archTree), [archTree])

  const filteredItems = useMemo(
    () => filterArchParentTreeByKeyword(flatItems, keyword),
    [flatItems, keyword],
  )

  const selectedNode = useMemo(() => {
    if (value === null || value <= 0) return null
    return archTree.find(n => n.id === value) ?? null
  }, [archTree, value])

  const handleClear = (e: React.MouseEvent) => {
    e.stopPropagation()
    if (disabled) return
    onChange(null, null)
  }

  const handleSelect = (node: ArchTreeNodeOption) => {
    onChange(node.id, node)
    setOpen(false)
    setKeyword('')
  }

  return (
    <div ref={containerRef} className="code-mrepo-arch-tree-select">
      <div
        role="button"
        tabIndex={disabled ? -1 : 0}
        aria-expanded={open}
        className={`code-mrepo-arch-tree-trigger${open ? ' code-mrepo-arch-tree-trigger--open' : ''}${disabled ? ' code-mrepo-arch-tree-trigger--disabled' : ''}`}
        onClick={() => {
          if (!disabled) setOpen(prev => !prev)
        }}
        onKeyDown={(e) => {
          if (disabled) return
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault()
            setOpen(prev => !prev)
          } else if (e.key === 'Escape') {
            setOpen(false)
          }
        }}
      >
        {selectedNode ? (
          <span className="code-mrepo-arch-tree-value" title={selectedNode.full_path}>
            {selectedNode.full_path || selectedNode.name_cn || selectedNode.identifier}
          </span>
        ) : (
          <span className="code-mrepo-arch-tree-placeholder">{placeholder}</span>
        )}

        {allowClear && selectedNode && !disabled && (
          <button
            type="button"
            className="code-mrepo-arch-tree-clear"
            title="清空选择"
            onClick={handleClear}
          >
            <X size={13} />
          </button>
        )}

        <span className="code-mrepo-arch-tree-arrow">
          <ChevronDown size={14} />
        </span>
      </div>

      {open && !disabled && (
        <div className="code-mrepo-arch-tree-dropdown">
          <div className="code-mrepo-arch-tree-search-box">
            <input
              type="text"
              value={keyword}
              onChange={(e) => setKeyword(e.target.value)}
              placeholder="搜索产品 / 子系统 / 功能组..."
              className="code-mrepo-arch-tree-search-input"
              autoFocus
              onKeyDown={(e) => {
                if (e.key === 'Escape') setOpen(false)
              }}
            />
          </div>

          <div className="code-mrepo-arch-tree-list">
            {filteredItems.length === 0 ? (
              <div className="code-mrepo-arch-tree-empty">暂无匹配的架构树节点</div>
            ) : (
              filteredItems.map(({ node, depth, selectable, directChildCount, directAvailableCount }) => {
                const isSelected = value === node.id
                return (
                  <div
                    key={node.id}
                    aria-disabled={!selectable}
                    title={node.full_path}
                    className={`code-mrepo-arch-tree-option${isSelected ? ' code-mrepo-arch-tree-option--selected' : ''}${!selectable ? ' code-mrepo-arch-tree-option--disabled' : ''}`}
                    style={{ paddingLeft: `${12 + depth * 16}px` }}
                    onClick={() => {
                      if (selectable) handleSelect(node)
                    }}
                  >
                    <span className="code-mrepo-arch-tree-option-main">
                      {depth > 0 && <span className="code-mrepo-arch-tree-branch">└</span>}
                      <span
                        className={`code-mrepo-arch-tree-type-tag code-mrepo-arch-tree-type-tag--${node.type}`}
                      >
                        {getArchTypeLabel(node.type)}
                      </span>
                      <span className="code-mrepo-arch-tree-option-name">
                        {node.name_cn || node.name_en || node.identifier}
                      </span>
                      <span className="code-mrepo-arch-tree-option-code">{node.identifier}</span>
                    </span>
                    {selectable && (
                      <span className="code-mrepo-arch-tree-option-count">
                        {directChildCount > 0
                          ? `可绑 ${directAvailableCount}/${directChildCount}`
                          : '无下级'}
                      </span>
                    )}
                  </div>
                )
              })
            )}
          </div>
        </div>
      )}
    </div>
  )
}
