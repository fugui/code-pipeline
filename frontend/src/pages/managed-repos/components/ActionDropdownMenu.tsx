import React, { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { MoreHorizontal } from 'lucide-react'

export interface ActionDropdownItem {
  key: string
  label: string
  icon?: React.ReactNode
  tone?: 'default' | 'danger' | 'success'
  disabled?: boolean
  title?: string
  dividerBefore?: boolean
  onClick: () => void
}

export interface ActionDropdownMenuProps {
  items: ActionDropdownItem[]
  ariaLabel?: string
  triggerTitle?: string
  disabled?: boolean
  triggerLabel?: React.ReactNode
  triggerClassName?: string
}

interface MenuCoords {
  top: number
  right: number
}

const ESTIMATED_ITEM_HEIGHT = 36
const MENU_PADDING = 16
const VIEWPORT_MARGIN = 8

export const ActionDropdownMenu: React.FC<ActionDropdownMenuProps> = ({
  items,
  ariaLabel = '更多操作',
  triggerTitle = '更多操作',
  disabled = false,
  triggerLabel,
  triggerClassName,
}) => {
  const [open, setOpen] = useState(false)
  const [coords, setCoords] = useState<MenuCoords>({ top: 0, right: 0 })
  const triggerRef = useRef<HTMLButtonElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)

  const updatePosition = useCallback(() => {
    const btn = triggerRef.current
    if (!btn) return
    const rect = btn.getBoundingClientRect()
    const estimatedHeight = Math.min(320, items.length * ESTIMATED_ITEM_HEIGHT + MENU_PADDING)
    const spaceBelow = window.innerHeight - rect.bottom - VIEWPORT_MARGIN
    const shouldFlipUp = spaceBelow < estimatedHeight && rect.top - VIEWPORT_MARGIN > estimatedHeight
    const top = shouldFlipUp
      ? Math.max(VIEWPORT_MARGIN, rect.top - estimatedHeight - 4)
      : Math.min(window.innerHeight - VIEWPORT_MARGIN - 40, rect.bottom + 4)
    const right = Math.max(VIEWPORT_MARGIN, window.innerWidth - rect.right)
    setCoords({ top, right })
  }, [items.length])

  useLayoutEffect(() => {
    if (!open) return
    updatePosition()
  }, [open, updatePosition])

  useEffect(() => {
    if (!open) return
    const handleMouseDown = (e: MouseEvent) => {
      const target = e.target as Node
      if (triggerRef.current?.contains(target) || menuRef.current?.contains(target)) {
        return
      }
      setOpen(false)
    }
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false)
        triggerRef.current?.focus()
      }
    }
    const handleCloseOnViewportChange = () => setOpen(false)

    document.addEventListener('mousedown', handleMouseDown)
    document.addEventListener('keydown', handleKeyDown)
    window.addEventListener('scroll', handleCloseOnViewportChange, true)
    window.addEventListener('resize', handleCloseOnViewportChange)
    return () => {
      document.removeEventListener('mousedown', handleMouseDown)
      document.removeEventListener('keydown', handleKeyDown)
      window.removeEventListener('scroll', handleCloseOnViewportChange, true)
      window.removeEventListener('resize', handleCloseOnViewportChange)
    }
  }, [open])

  if (items.length === 0) return null

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        disabled={disabled}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label={ariaLabel}
        title={triggerTitle}
        onClick={(e) => {
          e.stopPropagation()
          setOpen(prev => !prev)
        }}
        className={triggerClassName || 'btn btn-secondary btn-small code-mrepo-more-btn'}
      >
        {triggerLabel ?? <MoreHorizontal size={15} />}
      </button>

      {open &&
        createPortal(
          <div
            ref={menuRef}
            role="menu"
            className="code-mrepo-dropdown-menu"
            style={{ top: coords.top, right: coords.right }}
          >
            {items.map(item => (
              <React.Fragment key={item.key}>
                {item.dividerBefore && <div className="code-mrepo-dropdown-divider" role="separator" />}
                <button
                  type="button"
                  role="menuitem"
                  disabled={item.disabled}
                  title={item.title}
                  onClick={(e) => {
                    e.stopPropagation()
                    if (item.disabled) return
                    setOpen(false)
                    item.onClick()
                  }}
                  className={`code-mrepo-dropdown-action${item.tone === 'danger' ? ' code-mrepo-dropdown-action--danger' : ''}${item.tone === 'success' ? ' code-mrepo-dropdown-action--success' : ''}`}
                >
                  {item.icon && <span className="code-mrepo-dropdown-action-icon">{item.icon}</span>}
                  <span>{item.label}</span>
                </button>
              </React.Fragment>
            ))}
          </div>,
          document.body,
        )}
    </>
  )
}
