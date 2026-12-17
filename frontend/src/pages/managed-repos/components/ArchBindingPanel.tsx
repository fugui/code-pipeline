import React, { useEffect, useMemo, useState } from 'react'
import { ExternalLink, Layers, RefreshCw } from 'lucide-react'
import type { ApprovalArchBindingItem, ArchTreeNodeOption } from '../../../types'
import {
  MAX_ARCH_BINDINGS_PER_REPO,
  getArchCandidateState,
  getDirectBindableChildren,
  resolveSubsystemForSelection,
  type ArchCandidateState,
} from '../../../utils/approvalHelpers'
import { usePipelineRouting } from '../../../utils/routing'
import { ArchTreeSelect } from './ArchTreeSelect'

export interface ArchBindingPanelProps {
  archTree: ArchTreeNodeOption[]
  archBindings: ApprovalArchBindingItem[]
  onArchBindingsChange: React.Dispatch<React.SetStateAction<ApprovalArchBindingItem[]>>
  onRefreshArchTree: () => void
  existingBoundIds?: number[]
  lockedSubsystemId?: number | null
  title?: string
  hint?: string
  required?: boolean
  showArchManageLink?: boolean
  clearBindingsOnParentChange?: boolean
  resetKey?: string | number | boolean | null
  onParentChange?: (parentId: number | null, node?: ArchTreeNodeOption | null) => void
}

function getCandidateStatusPillClass(statusType: ArchCandidateState['statusType']): string {
  switch (statusType) {
    case 'selected':
      return 'code-mrepo-pill code-mrepo-pill--primary'
    case 'available':
      return 'code-mrepo-pill code-mrepo-pill--success'
    case 'pending':
      return 'code-mrepo-pill code-mrepo-pill--warning'
    default:
      return 'code-mrepo-pill code-mrepo-pill--muted'
  }
}

export const ArchBindingPanel: React.FC<ArchBindingPanelProps> = ({
  archTree,
  archBindings,
  onArchBindingsChange,
  onRefreshArchTree,
  existingBoundIds = [],
  lockedSubsystemId = null,
  title = '绑定架构元素',
  hint = '须先在架构元素管理中创建，再勾选直接下级绑定',
  required = true,
  showArchManageLink = false,
  clearBindingsOnParentChange = false,
  resetKey,
  onParentChange,
}) => {
  const { isEmbedded, resolveHostPath } = usePipelineRouting()
  const [selectedParentId, setSelectedParentId] = useState<number | null>(null)
  const [onlyBindable, setOnlyBindable] = useState(true)
  const [isRefreshingTree, setIsRefreshingTree] = useState(false)

  const archNodeMap = useMemo(() => {
    const map = new Map<number, ArchTreeNodeOption>()
    for (const node of archTree) {
      map.set(node.id, node)
    }
    return map
  }, [archTree])

  useEffect(() => {
    setSelectedParentId(null)
    setOnlyBindable(true)
  }, [resetKey])

  useEffect(() => {
    if (selectedParentId === null && archBindings.length > 0) {
      const firstNode = archNodeMap.get(archBindings[0].element_id)
      if (firstNode?.parent_id) {
        setSelectedParentId(firstNode.parent_id)
      }
    }
  }, [archBindings, archNodeMap, selectedParentId])

  const selectedIds = useMemo(() => archBindings.map(b => b.element_id), [archBindings])

  const bindingById = useMemo(() => {
    const map = new Map<number, ApprovalArchBindingItem>()
    for (const item of archBindings) {
      map.set(item.element_id, item)
    }
    return map
  }, [archBindings])

  const derivedSubInfo = useMemo(() => {
    const combinedIds = Array.from(new Set([...existingBoundIds, ...selectedIds]))
    if (combinedIds.length > 0) {
      return resolveSubsystemForSelection(combinedIds, archTree)
    }
    if (lockedSubsystemId) {
      const subNode = archNodeMap.get(lockedSubsystemId)
      if (subNode) {
        return { productId: subNode.product_id, subsystemId: subNode.id }
      }
      return { subsystemId: lockedSubsystemId }
    }
    if (selectedParentId) {
      const parentNode = archNodeMap.get(selectedParentId)
      if (parentNode?.subsystem_id) {
        return { productId: parentNode.product_id, subsystemId: parentNode.subsystem_id }
      }
    }
    return {}
  }, [existingBoundIds, selectedIds, archTree, lockedSubsystemId, selectedParentId, archNodeMap])

  const derivedSubLabel = useMemo(() => {
    if (!derivedSubInfo.subsystemId) return '请先选择父级架构元素并勾选需要绑定的直接下级节点'
    const sub = archNodeMap.get(derivedSubInfo.subsystemId)
    if (!sub) return `子系统 #${derivedSubInfo.subsystemId}`
    return sub.full_path || sub.name_cn || sub.identifier
  }, [derivedSubInfo.subsystemId, archNodeMap])

  const directChildren = useMemo(
    () => getDirectBindableChildren(selectedParentId, archTree),
    [selectedParentId, archTree],
  )

  const candidateRows = useMemo(
    () =>
      directChildren.map(node => ({
        node,
        state: getArchCandidateState(node, selectedIds, archTree, MAX_ARCH_BINDINGS_PER_REPO, {
          existingBoundIds,
          lockedSubsystemId,
        }),
      })),
    [directChildren, selectedIds, archTree, existingBoundIds, lockedSubsystemId],
  )

  const bindableCount = useMemo(
    () => candidateRows.filter(r => r.state.selectable || r.state.selected).length,
    [candidateRows],
  )

  const visibleCandidateRows = useMemo(() => {
    if (!onlyBindable) return candidateRows
    return candidateRows.filter(r => r.state.selectable || r.state.selected)
  }, [candidateRows, onlyBindable])

  const handleSelectParent = (nextParentId: number | null, node?: ArchTreeNodeOption | null) => {
    setSelectedParentId(nextParentId)
    if (clearBindingsOnParentChange && archBindings.length > 0) {
      const curParentId = archNodeMap.get(archBindings[0].element_id)?.parent_id ?? null
      if (curParentId !== nextParentId) {
        onArchBindingsChange([])
      }
    }
    onParentChange?.(nextParentId, node)
  }

  const handleToggleArchNode = (node: ArchTreeNodeOption, state: ArchCandidateState) => {
    if (state.selected) {
      onArchBindingsChange(prev => prev.filter(item => item.element_id !== node.id))
      return
    }
    if (!state.selectable) return
    onArchBindingsChange(prev => {
      if (prev.some(item => item.element_id === node.id)) return prev
      return [
        ...prev,
        {
          element_id: node.id,
          subdirectory: node.subdirectory || '',
          path_snapshot: node.full_path,
          identifier: node.identifier,
          name_cn: node.name_cn,
          type: node.type,
          fd_code: node.fd_code,
        },
      ]
    })
  }

  const handleRefreshTreeClick = () => {
    onRefreshArchTree()
    setIsRefreshingTree(true)
    window.setTimeout(() => setIsRefreshingTree(false), 500)
  }

  const totalBoundCount = existingBoundIds.length + archBindings.length

  return (
    <div className="code-mrepo-arch-panel">
      <div className="code-mrepo-arch-panel-header">
        <div className="code-mrepo-arch-panel-title">
          <Layers size={15} />
          <span>{title}</span>
          {required && <span className="code-mrepo-required">*</span>}
          {hint && <span className="code-mrepo-arch-panel-hint">{hint}</span>}
        </div>
        <div className="code-mrepo-arch-panel-actions">
          <button
            type="button"
            onClick={handleRefreshTreeClick}
            className="btn btn-secondary btn-small"
            title="重新拉取最新架构树"
          >
            <RefreshCw size={13} className={isRefreshingTree ? 'code-mrepo-spin' : undefined} />
            <span>刷新列表</span>
          </button>
          {showArchManageLink && isEmbedded && (
            <a
              href={resolveHostPath('/admin/teams/architecture')}
              target="_blank"
              rel="noopener noreferrer"
              className="btn btn-secondary btn-small code-mrepo-arch-manage-link"
              title="在新标签页打开架构元素管理（不丢失当前表单填写）"
            >
              <span>架构元素管理</span>
              <ExternalLink size={12} />
            </a>
          )}
        </div>
      </div>

      {/* 树状父级选择器 */}
      <div className="code-mrepo-field-group">
        <label className="code-mrepo-label">选择架构元素（子系统 / 功能组）</label>
        <ArchTreeSelect
          archTree={archTree}
          value={selectedParentId}
          onChange={handleSelectParent}
        />
      </div>

      {/* 状态栏 */}
      <div className="code-mrepo-arch-toolbar-meta">
        <label className="code-mrepo-checkbox-label">
          <input
            type="checkbox"
            checked={onlyBindable}
            onChange={(e) => setOnlyBindable(e.target.checked)}
            className="code-mrepo-checkbox-auto"
          />
          <span>仅看可绑定</span>
        </label>
        <div className="code-mrepo-arch-stats">
          <span>
            直接下级 {candidateRows.length} 项（可绑 {bindableCount} 项）
          </span>
          <span className="code-mrepo-arch-stats-sep">·</span>
          <span>
            本次已选 <strong>{archBindings.length}</strong>
            {existingBoundIds.length > 0 ? `（含原已绑共 ${totalBoundCount}）` : ''} /{' '}
            {MAX_ARCH_BINDINGS_PER_REPO}
          </span>
          {totalBoundCount >= 2 && (
            <span className="code-mrepo-pill code-mrepo-pill--primary">Monorepo</span>
          )}
          {archBindings.length > 0 && (
            <button
              type="button"
              onClick={() => onArchBindingsChange([])}
              className="btn btn-secondary btn-small"
            >
              清空已选
            </button>
          )}
        </div>
      </div>

      {/* 单一表格：仅显示所选架构元素的直接下级（仅一级），选中后行内编辑 Path */}
      <div className="code-mrepo-arch-table-scroll">
        <table className="code-mrepo-arch-table">
          <thead>
            <tr>
              <th className="code-mrepo-arch-col-check">选择</th>
              <th>架构元素</th>
              <th className="code-mrepo-arch-col-type">类型</th>
              <th>代码路径 (Path)</th>
              <th className="code-mrepo-arch-col-status">状态</th>
            </tr>
          </thead>
          <tbody>
            {selectedParentId === null ? (
              <tr>
                <td colSpan={5} className="code-mrepo-arch-table-empty">
                  <div className="code-mrepo-arch-empty-body">
                    <span>
                      请先在上方架构树中选择父级节点（子系统或功能组），下方将展示其直接下级架构元素。
                    </span>
                  </div>
                </td>
              </tr>
            ) : visibleCandidateRows.length === 0 ? (
              <tr>
                <td colSpan={5} className="code-mrepo-arch-table-empty">
                  <div className="code-mrepo-arch-empty-body">
                    <span>
                      {candidateRows.length === 0
                        ? '该架构节点下暂无直接下级功能组或模块；请联系架构师在架构树维护后点击刷新。'
                        : '当前节点下暂无可绑定直接下级，可取消「仅看可绑定」查看占用情况。'}
                    </span>
                    {onlyBindable && candidateRows.length > 0 && (
                      <div className="code-mrepo-arch-empty-actions">
                        <button
                          type="button"
                          onClick={() => setOnlyBindable(false)}
                          className="btn btn-secondary btn-small"
                        >
                          显示全部下级
                        </button>
                      </div>
                    )}
                  </div>
                </td>
              </tr>
            ) : (
              visibleCandidateRows.map(({ node, state }) => {
                const disabled = !state.selectable && !state.selected
                const binding = bindingById.get(node.id)
                return (
                  <tr
                    key={node.id}
                    onClick={() => {
                      if (!disabled) handleToggleArchNode(node, state)
                    }}
                    title={disabled ? state.reason : node.full_path}
                    className={`code-mrepo-arch-row${state.selected ? ' code-mrepo-arch-row--selected' : ''}${disabled ? ' code-mrepo-arch-row--disabled' : ''}`}
                  >
                    <td className="code-mrepo-arch-col-check">
                      <input
                        type="checkbox"
                        checked={state.selected}
                        disabled={disabled}
                        onClick={(e) => e.stopPropagation()}
                        onChange={() => handleToggleArchNode(node, state)}
                        className="code-mrepo-checkbox-auto"
                        aria-label={`选择 ${node.name_cn || node.identifier}`}
                      />
                    </td>
                    <td>
                      <div className="code-mrepo-arch-cell-name">
                        <div className="code-mrepo-arch-name-row">
                          <span className="code-mrepo-arch-name-main">
                            {node.name_cn || node.name_en || node.identifier}
                          </span>
                          {node.fd_code && (
                            <span className="code-mrepo-pill code-mrepo-pill--muted">
                              {node.fd_code}
                            </span>
                          )}
                        </div>
                        <span className="code-mrepo-arch-code">{node.identifier}</span>
                      </div>
                    </td>
                    <td className="code-mrepo-arch-col-type">
                      <span
                        className={`code-mrepo-pill ${node.type === 'group' ? 'code-mrepo-pill--primary' : 'code-mrepo-pill--muted'}`}
                      >
                        {node.type === 'group' ? '功能组' : '模块'}
                      </span>
                    </td>
                    <td className="code-mrepo-arch-col-path">
                      {state.selected && binding ? (
                        <input
                          type="text"
                          placeholder="可选，如 src/auth"
                          value={binding.subdirectory || ''}
                          onClick={(e) => e.stopPropagation()}
                          onChange={(e) => {
                            const val = e.target.value
                            onArchBindingsChange(prev =>
                              prev.map(row =>
                                row.element_id === node.id ? { ...row, subdirectory: val } : row,
                              ),
                            )
                          }}
                          className="code-mrepo-input code-mrepo-arch-cell-input"
                          aria-label={`${node.name_cn || node.identifier} 代码路径`}
                        />
                      ) : (
                        <span className="code-mrepo-arch-path-readonly">
                          {node.subdirectory || '—'}
                        </span>
                      )}
                    </td>
                    <td className="code-mrepo-arch-col-status">
                      <span
                        className={getCandidateStatusPillClass(state.statusType)}
                        title={state.reason}
                      >
                        {state.reason}
                      </span>
                    </td>
                  </tr>
                )
              })
            )}
          </tbody>
        </table>
      </div>

      <div className="code-mrepo-arch-derived">
        <span className="code-mrepo-arch-derived-label">自动识别归属子系统：</span>
        <span
          className={
            derivedSubInfo.error ? 'code-mrepo-error-text' : 'code-mrepo-arch-derived-value'
          }
        >
          {derivedSubInfo.error || derivedSubLabel}
        </span>
      </div>
    </div>
  )
}
