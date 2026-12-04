import React, { useEffect, useMemo, useRef, useState } from 'react'
import {
  DepartmentTreeSelect,
  Drawer,
  getShortDepartmentPath,
  useOutsideClick,
  type Department,
} from '@code/common'
import {
  AlertCircle,
  ExternalLink,
  Layers,
  Lock,
  Plus,
  RefreshCw,
  Search,
  X,
} from 'lucide-react'
import type {
  ApprovalArchBindingItem,
  ArchTreeNodeOption,
} from '../../../types'
import {
  MAX_ARCH_BINDINGS_PER_REPO,
  getArchCandidateState,
  getDirectBindableChildren,
  resolveSubsystemForSelection,
  type ArchCandidateState,
} from '../../../utils/approvalHelpers'
import { usePipelineRouting } from '../../../utils/routing'
import {
  CREATE_LANGUAGE_OPTIONS,
  MACHINE_TYPE_OPTIONS,
  isAnyAncestorHidden,
  type CurrentUserInfo,
  type ManagedGroup,
  type SystemUserOption,
} from '../types'
import { ArchTreeSelect } from './ArchTreeSelect'

export interface CreateRepoModalProps {
  open: boolean
  groups: ManagedGroup[]
  systemUsers: SystemUserOption[]
  systemDepartments: Department[]
  archTree: ArchTreeNodeOption[]
  currentUser: CurrentUserInfo | null
  newRepoName: string
  newRepoGroup: number
  newRepoOwnerID: number | ''
  ownerSearchQuery: string
  showOwnerDropdown: boolean
  newRepoDepartmentID: number | ''
  newRepoLanguage: string
  newRepoMachineTypes: string[]
  newRepoTags: string
  newRepoDescription: string
  newRepoDefaultBranch: string
  archBindings: ApprovalArchBindingItem[]
  isSubmitting: boolean
  onClose: () => void
  onSubmit: (e: React.FormEvent) => void
  onRepoNameChange: (val: string) => void
  onRepoGroupChange: (val: number) => void
  onRepoOwnerIDChange: (val: number | '') => void
  onOwnerSearchQueryChange: (val: string) => void
  onShowOwnerDropdownChange: (val: boolean) => void
  onRepoProductIDChange: (val: number | '') => void
  onRepoSubsystemIDChange: (val: number | '') => void
  onRepoDepartmentIDChange: (val: number | '') => void
  onRepoLanguageChange: (val: string) => void
  onRepoMachineTypesChange: React.Dispatch<React.SetStateAction<string[]>>
  onRepoTagsChange: (val: string) => void
  onRepoDescriptionChange: (val: string) => void
  onRepoDefaultBranchChange: (val: string) => void
  onArchBindingsChange: React.Dispatch<React.SetStateAction<ApprovalArchBindingItem[]>>
  onRefreshArchTree: () => void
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

export const CreateRepoModal: React.FC<CreateRepoModalProps> = ({
  open,
  groups,
  systemUsers,
  systemDepartments,
  archTree,
  currentUser,
  newRepoName,
  newRepoGroup,
  newRepoOwnerID,
  ownerSearchQuery,
  showOwnerDropdown,
  newRepoDepartmentID,
  newRepoLanguage,
  newRepoMachineTypes,
  newRepoTags,
  newRepoDescription,
  newRepoDefaultBranch,
  archBindings,
  isSubmitting,
  onClose,
  onSubmit,
  onRepoNameChange,
  onRepoGroupChange,
  onRepoOwnerIDChange,
  onOwnerSearchQueryChange,
  onShowOwnerDropdownChange,
  onRepoProductIDChange,
  onRepoSubsystemIDChange,
  onRepoDepartmentIDChange,
  onRepoLanguageChange,
  onRepoMachineTypesChange,
  onRepoTagsChange,
  onRepoDescriptionChange,
  onRepoDefaultBranchChange,
  onArchBindingsChange,
  onRefreshArchTree,
}) => {
  const { isEmbedded, resolveHostPath } = usePipelineRouting()
  const ownerPickerRef = useRef<HTMLDivElement>(null)
  useOutsideClick(ownerPickerRef, () => onShowOwnerDropdownChange(false))

  const [selectedParentId, setSelectedParentId] = useState<number | null>(null)
  const [onlyBindable, setOnlyBindable] = useState(true)
  const [isRefreshingTree, setIsRefreshingTree] = useState(false)

  const selectedOwner =
    newRepoOwnerID !== '' ? systemUsers.find(u => u.id === newRepoOwnerID) : undefined
  const selectedOwnerDisplay = selectedOwner
    ? `${selectedOwner.name} (${selectedOwner.employee_id || selectedOwner.username || selectedOwner.id})`
    : ''

  const matchedUsers = systemUsers.filter(u => {
    if (!ownerSearchQuery.trim()) return true
    const q = ownerSearchQuery.toLowerCase()
    return (
      u.name.toLowerCase().includes(q) ||
      (u.username && u.username.toLowerCase().includes(q)) ||
      (u.email && u.email.toLowerCase().includes(q)) ||
      (u.employee_id && u.employee_id.toLowerCase().includes(q))
    )
  })

  const archNodeMap = useMemo(() => {
    const map = new Map<number, ArchTreeNodeOption>()
    for (const node of archTree) {
      map.set(node.id, node)
    }
    return map
  }, [archTree])

  useEffect(() => {
    if (!open) {
      setSelectedParentId(null)
      setOnlyBindable(true)
      return
    }
    if (selectedParentId === null && archBindings.length > 0) {
      const firstNode = archNodeMap.get(archBindings[0].element_id)
      if (firstNode?.parent_id) {
        setSelectedParentId(firstNode.parent_id)
      }
    }
  }, [open, archBindings, archNodeMap, selectedParentId])

  const selectedIds = useMemo(() => archBindings.map(b => b.element_id), [archBindings])

  const bindingById = useMemo(() => {
    const map = new Map<number, ApprovalArchBindingItem>()
    for (const item of archBindings) {
      map.set(item.element_id, item)
    }
    return map
  }, [archBindings])

  // 自动反推所属子系统
  const derivedSubInfo = useMemo(() => {
    if (selectedIds.length > 0) {
      return resolveSubsystemForSelection(selectedIds, archTree)
    }
    if (selectedParentId) {
      const parentNode = archNodeMap.get(selectedParentId)
      if (parentNode?.subsystem_id) {
        return { productId: parentNode.product_id, subsystemId: parentNode.subsystem_id }
      }
    }
    return {}
  }, [selectedIds, archTree, selectedParentId, archNodeMap])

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
        state: getArchCandidateState(node, selectedIds, archTree, MAX_ARCH_BINDINGS_PER_REPO),
      })),
    [directChildren, selectedIds, archTree],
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
    if (archBindings.length > 0) {
      const curParentId = archNodeMap.get(archBindings[0].element_id)?.parent_id ?? null
      if (curParentId !== nextParentId) {
        onArchBindingsChange([])
      }
    }
    onRepoProductIDChange(node?.product_id ?? '')
    onRepoSubsystemIDChange(node?.subsystem_id ?? '')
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

  return (
    <Drawer
      open={open}
      onClose={onClose}
      width="min(860px, 94vw)"
      title="申请新建被管代码仓"
      subtitle="标准化远程仓库配置、独立审核流程与架构元素强制绑定"
      className="code-mrepo-create-drawer"
    >
      {open && (
        <form onSubmit={onSubmit} className="code-mrepo-create-form">
          <div className="code-mrepo-create-banner-wrap">
            <div className="code-mrepo-create-banner">
              <div className="code-mrepo-create-banner-inner">
                <AlertCircle size={16} className="code-mrepo-alert-icon" />
                <div>
                  <strong className="code-mrepo-create-banner-title">代码仓创建审批与架构绑定说明：</strong>
                  <div className="code-mrepo-create-banner-desc">
                    新建代码仓一律实行独立审核制并<strong>强制绑定架构元素</strong>。审核通过后，系统自动创建远程仓库、配置门禁并原子同步纳管至 CodeBench 台账与架构树。
                  </div>
                </div>
              </div>
            </div>
          </div>

          <div className="code-mrepo-create-scroll">
            {/* 1. 基础配置 */}
            <div className="code-mrepo-create-section">1. 基础配置</div>

            <div className="code-mrepo-form-grid-2">
              <div className="code-mrepo-field-group">
                <label className="code-mrepo-label">
                  归属嵌套组 <span className="code-mrepo-required">*</span>
                </label>
                <select
                  required
                  value={newRepoGroup}
                  onChange={(e) => onRepoGroupChange(Number(e.target.value))}
                  className="code-mrepo-input"
                >
                  <option value={0}>请选择归属组织 Group...</option>
                  {groups
                    .filter(g => !g.is_hidden && !isAnyAncestorHidden(g, groups))
                    .map(g => (
                      <option key={g.id} value={g.id}>
                        {g.full_path}
                      </option>
                    ))}
                </select>
              </div>

              <div className="code-mrepo-field-group">
                <label className="code-mrepo-label">
                  仓库名称 <span className="code-mrepo-required">*</span>
                </label>
                <input
                  type="text"
                  required
                  placeholder="例如：auth-service"
                  value={newRepoName}
                  onChange={(e) => onRepoNameChange(e.target.value)}
                  className="code-mrepo-input"
                />
              </div>
            </div>

            <div className="code-mrepo-field-group">
              <label className="code-mrepo-label">主分支名称 (Default Main Branch)</label>
              <div className="code-mrepo-radio-row">
                <label className="code-mrepo-radio-label">
                  <input
                    type="radio"
                    name="defaultBranch"
                    value="master"
                    checked={newRepoDefaultBranch === 'master'}
                    onChange={e => onRepoDefaultBranchChange(e.target.value)}
                  />
                  <span className="code-mrepo-radio-main">master</span>
                  <span className="code-mrepo-radio-sub">(经典主干)</span>
                </label>
                <label className="code-mrepo-radio-label">
                  <input
                    type="radio"
                    name="defaultBranch"
                    value="main"
                    checked={newRepoDefaultBranch === 'main'}
                    onChange={e => onRepoDefaultBranchChange(e.target.value)}
                  />
                  <span className="code-mrepo-radio-main">main</span>
                  <span className="code-mrepo-radio-sub">(标准主干)</span>
                </label>
              </div>
            </div>

            {/* 2. 归属与架构元素强制绑定 */}
            <div className="code-mrepo-create-section code-mrepo-create-section--spaced">
              2. 归属与架构元素强制绑定
            </div>

            <div className="code-mrepo-form-grid-2">
              <div ref={ownerPickerRef} className="code-mrepo-owner-picker">
                <div className="code-mrepo-owner-header">
                  <label className="code-mrepo-label">
                    责任人 <span className="code-mrepo-required">*</span>
                  </label>
                  {currentUser && (
                    <button
                      type="button"
                      onClick={() => {
                        if (currentUser.id) {
                          onRepoOwnerIDChange(currentUser.id)
                          onOwnerSearchQueryChange('')
                          onShowOwnerDropdownChange(false)
                        }
                      }}
                      className={`code-mrepo-assign-me-btn ${newRepoOwnerID === currentUser.id ? 'code-mrepo-assign-me-btn--active' : ''}`.trim()}
                    >
                      {newRepoOwnerID === currentUser.id ? '✓ 已指派对自己' : '👤 指派给我'}
                    </button>
                  )}
                </div>
                <div className="code-mrepo-rel">
                  <input
                    type="text"
                    required={!newRepoOwnerID}
                    placeholder={selectedOwnerDisplay || '输入姓名或工号搜索...'}
                    value={showOwnerDropdown ? ownerSearchQuery : selectedOwnerDisplay || ownerSearchQuery}
                    onFocus={() => {
                      onShowOwnerDropdownChange(true)
                      onOwnerSearchQueryChange('')
                    }}
                    onChange={(e) => {
                      onOwnerSearchQueryChange(e.target.value)
                      onShowOwnerDropdownChange(true)
                      if (!e.target.value) {
                        onRepoOwnerIDChange('')
                      }
                    }}
                    className="code-mrepo-input--search"
                  />
                  {newRepoOwnerID !== '' ? (
                    <button
                      type="button"
                      onClick={() => {
                        onRepoOwnerIDChange('')
                        onOwnerSearchQueryChange('')
                      }}
                      className="code-mrepo-owner-clear"
                      title="清除选中"
                    >
                      <X size={14} />
                    </button>
                  ) : (
                    <Search size={14} className="code-mrepo-owner-search-icon" />
                  )}
                </div>

                {showOwnerDropdown && (
                  <div className="code-mrepo-dropdown">
                    {currentUser &&
                      (!ownerSearchQuery ||
                        currentUser.name?.includes(ownerSearchQuery) ||
                        (currentUser.email && currentUser.email.includes(ownerSearchQuery))) && (
                        <div
                          onClick={() => {
                            if (currentUser.id) {
                              onRepoOwnerIDChange(currentUser.id)
                              onShowOwnerDropdownChange(false)
                              onOwnerSearchQueryChange('')
                            }
                          }}
                          className={`code-mrepo-owner-option code-mrepo-owner-option--self ${currentUser.id === Number(newRepoOwnerID) ? 'code-mrepo-owner-option--selected' : ''}`.trim()}
                        >
                          <span>
                            <span className="code-mrepo-owner-self-title">
                              ⭐ 我 (当前账号: {currentUser.name})
                            </span>
                            <span className="code-mrepo-owner-meta">
                              ({currentUser.employee_id || currentUser.id})
                            </span>
                          </span>
                          <span className="code-mrepo-owner-badge">快捷指派</span>
                        </div>
                      )}

                    {matchedUsers
                      .filter(u => !currentUser || u.id !== currentUser.id)
                      .slice(0, 100)
                      .map(u => (
                        <div
                          key={u.id}
                          onClick={() => {
                            onRepoOwnerIDChange(u.id)
                            onShowOwnerDropdownChange(false)
                            onOwnerSearchQueryChange('')
                          }}
                          className={`code-mrepo-owner-option ${u.id === Number(newRepoOwnerID) ? 'code-mrepo-owner-option--selected' : ''}`.trim()}
                        >
                          <span>
                            <span className="code-mrepo-owner-name">{u.name}</span>
                            <span className="code-mrepo-owner-meta">
                              ({u.employee_id || u.username || u.id})
                            </span>
                          </span>
                          {u.department_name && (
                            <span className="code-mrepo-owner-dept" title={u.department_name}>
                              {getShortDepartmentPath(u.department_name, 2)}
                            </span>
                          )}
                        </div>
                      ))}

                    {matchedUsers.length === 0 &&
                      (!currentUser ||
                        (ownerSearchQuery && !currentUser.name?.includes(ownerSearchQuery))) && (
                        <div className="code-mrepo-dropdown-empty">未找到匹配的人员</div>
                      )}
                  </div>
                )}
              </div>

              <div className="code-mrepo-field-group">
                <label className="code-mrepo-label">
                  所属部门 <span className="code-mrepo-required">*</span>
                </label>
                <DepartmentTreeSelect
                  departments={systemDepartments}
                  value={newRepoDepartmentID === '' ? null : newRepoDepartmentID}
                  onChange={(val) => onRepoDepartmentIDChange(val ?? '')}
                  placeholder="请选择所属部门..."
                  allowClear
                />
              </div>
            </div>

            {/* 架构元素强制绑定面板（树状选择父级 + 直接下级单表行内编辑 Path） */}
            <div className="code-mrepo-arch-panel">
              <div className="code-mrepo-arch-panel-header">
                <div className="code-mrepo-arch-panel-title">
                  <Layers size={15} />
                  <span>绑定架构元素</span>
                  <span className="code-mrepo-required">*</span>
                  <span className="code-mrepo-arch-panel-hint">
                    须先在架构元素管理中创建，再勾选直接下级绑定
                  </span>
                </div>
                <div className="code-mrepo-arch-panel-actions">
                  <button
                    type="button"
                    onClick={handleRefreshTreeClick}
                    className="btn btn-secondary btn-small"
                    title="重新拉取最新架构树"
                  >
                    <RefreshCw
                      size={13}
                      className={isRefreshingTree ? 'code-mrepo-spin' : undefined}
                    />
                    <span>刷新列表</span>
                  </button>
                  {isEmbedded && (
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
                    已选 <strong>{archBindings.length}</strong> / {MAX_ARCH_BINDINGS_PER_REPO}
                  </span>
                  {archBindings.length >= 2 && (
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
                                ? '该架构节点下暂无直接下级功能组或模块；请先前往「架构元素管理」创建后再点击刷新。'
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
                                        row.element_id === node.id
                                          ? { ...row, subdirectory: val }
                                          : row,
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
                <span className={derivedSubInfo.error ? 'code-mrepo-error-text' : 'code-mrepo-arch-derived-value'}>
                  {derivedSubInfo.error || derivedSubLabel}
                </span>
              </div>
            </div>

            {/* 3. 技术规格与分类 */}
            <div className="code-mrepo-create-section code-mrepo-create-section--spaced">
              3. 技术规格与分类
            </div>

            <div className="code-mrepo-form-grid-2">
              <div className="code-mrepo-field-group">
                <label className="code-mrepo-label">主要编程语言</label>
                <select
                  value={newRepoLanguage}
                  onChange={(e) => onRepoLanguageChange(e.target.value)}
                  className="code-mrepo-input"
                >
                  {CREATE_LANGUAGE_OPTIONS.map(opt => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                </select>
              </div>

              <div className="code-mrepo-field-group">
                <label className="code-mrepo-label">
                  设备 / 架构分类 <span className="code-mrepo-sublabel-muted">(多选)</span>
                </label>
                <div className="code-mrepo-machine-box">
                  {MACHINE_TYPE_OPTIONS.map(({ code, label }) => {
                    const checked = newRepoMachineTypes.includes(code)
                    return (
                      <label key={code} className="code-mrepo-checkbox-label">
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={(e) => {
                            if (e.target.checked) {
                              onRepoMachineTypesChange(prev => [...prev, code])
                            } else {
                              onRepoMachineTypesChange(prev => prev.filter(t => t !== code))
                            }
                          }}
                          className="code-mrepo-checkbox-auto"
                        />
                        <span>{label}</span>
                      </label>
                    )
                  })}
                </div>
              </div>
            </div>

            <div className="code-mrepo-field-group">
              <label className="code-mrepo-label">TAG (标签)</label>
              <input
                type="text"
                placeholder="多个标签英文逗号隔开，例如: core, auth, microservice"
                value={newRepoTags}
                onChange={(e) => onRepoTagsChange(e.target.value)}
                className="code-mrepo-input"
              />
            </div>

            <div className="code-mrepo-field-group">
              <label className="code-mrepo-label">详细描述与申请说明</label>
              <textarea
                rows={3}
                placeholder="请输入代码仓业务背景、核心职责与维护说明..."
                value={newRepoDescription}
                onChange={(e) => onRepoDescriptionChange(e.target.value)}
                className="code-mrepo-textarea"
              />
            </div>

            <div className="code-mrepo-drawer-card code-mrepo-sync-card code-mrepo-sync-card--locked">
              <Lock size={16} className="code-mrepo-sync-lock-icon" />
              <div className="code-mrepo-sync-card-text">
                <span className="code-mrepo-sync-card-title">
                  强制同步纳管至 CodeBench 共享台账并绑定所选架构元素
                </span>
                <span className="code-mrepo-sync-card-desc">
                  审核核准后将自动完成远程仓库创建、CodeBench 纳管与架构元素原子绑定，不可关闭
                </span>
              </div>
            </div>
          </div>

          <div className="code-mrepo-create-footer">
            <button type="button" onClick={onClose} className="btn btn-secondary" disabled={isSubmitting}>
              取消
            </button>
            <button type="submit" className="btn btn-primary" disabled={isSubmitting}>
              <Plus size={15} /> {isSubmitting ? '正在提交...' : '提交创建申请'}
            </button>
          </div>
        </form>
      )}
    </Drawer>
  )
}
