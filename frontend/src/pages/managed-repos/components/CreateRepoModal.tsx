import React, { useMemo, useRef, useState } from 'react'
import {
  DepartmentTreeSelect,
  Drawer,
  getShortDepartmentPath,
  useOutsideClick,
  type Department,
} from '@code/common'
import { AlertCircle, Layers, Lock, Plus, Search, Trash2, X } from 'lucide-react'
import type {
  ApprovalArchBindingItem,
  ApprovalArchCreateSpec,
  ArchTreeNodeOption,
} from '../../../types'
import {
  getArchNodeDisableReason,
  resolveSubsystemForSelection,
} from '../../../utils/approvalHelpers'
import {
  CREATE_LANGUAGE_OPTIONS,
  MACHINE_TYPE_OPTIONS,
  isAnyAncestorHidden,
  type CurrentUserInfo,
  type ManagedGroup,
  type SystemProductOption,
  type SystemSubsystemOption,
  type SystemUserOption,
} from '../types'

export interface CreateRepoModalProps {
  open: boolean
  groups: ManagedGroup[]
  systemUsers: SystemUserOption[]
  systemDepartments: Department[]
  systemProducts: SystemProductOption[]
  systemSubsystems: SystemSubsystemOption[]
  archTree: ArchTreeNodeOption[]
  currentUser: CurrentUserInfo | null
  newRepoName: string
  newRepoGroup: number
  newRepoOwnerID: number | ''
  ownerSearchQuery: string
  showOwnerDropdown: boolean
  newRepoProductID: number | ''
  newRepoSubsystemID: number | ''
  newRepoDepartmentID: number | ''
  newRepoLanguage: string
  newRepoMachineTypes: string[]
  newRepoTags: string
  newRepoDescription: string
  newRepoDefaultBranch: string
  archBindMode: 'existing' | 'create'
  archBindings: ApprovalArchBindingItem[]
  archCreateSpec: ApprovalArchCreateSpec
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
  onArchBindModeChange: (mode: 'existing' | 'create') => void
  onArchBindingsChange: React.Dispatch<React.SetStateAction<ApprovalArchBindingItem[]>>
  onArchCreateSpecChange: React.Dispatch<React.SetStateAction<ApprovalArchCreateSpec>>
}

export const CreateRepoModal: React.FC<CreateRepoModalProps> = ({
  open,
  groups,
  systemUsers,
  systemDepartments,
  systemProducts,
  systemSubsystems,
  archTree,
  currentUser,
  newRepoName,
  newRepoGroup,
  newRepoOwnerID,
  ownerSearchQuery,
  showOwnerDropdown,
  newRepoProductID,
  newRepoSubsystemID,
  newRepoDepartmentID,
  newRepoLanguage,
  newRepoMachineTypes,
  newRepoTags,
  newRepoDescription,
  newRepoDefaultBranch,
  archBindMode,
  archBindings,
  archCreateSpec,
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
  onArchBindModeChange,
  onArchBindingsChange,
  onArchCreateSpecChange,
}) => {
  const ownerPickerRef = useRef<HTMLDivElement>(null)
  useOutsideClick(ownerPickerRef, () => onShowOwnerDropdownChange(false))

  const [pendingPickNodeID, setPendingPickNodeID] = useState<number | ''>('')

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

  // 根据模式自动反推所属子系统
  const derivedSubInfo = useMemo(() => {
    if (archBindMode === 'existing') {
      const ids = archBindings.map(b => b.element_id)
      return resolveSubsystemForSelection(ids, archTree)
    }
    if (archCreateSpec.parent_id) {
      const parent = archNodeMap.get(archCreateSpec.parent_id)
      if (parent) {
        return { productId: parent.product_id, subsystemId: parent.subsystem_id }
      }
    }
    return {}
  }, [archBindMode, archBindings, archCreateSpec.parent_id, archTree, archNodeMap])

  const derivedSubLabel = useMemo(() => {
    if (!derivedSubInfo.subsystemId) return '请先选择绑定架构元素或父级节点后自动识别'
    const sub = archNodeMap.get(derivedSubInfo.subsystemId)
    if (!sub) return `子系统 #${derivedSubInfo.subsystemId}`
    return sub.full_path || sub.name_cn || sub.identifier
  }, [derivedSubInfo.subsystemId, archNodeMap])

  const bindableCandidates = useMemo(() => {
    return archTree.filter(node => {
      if (node.type !== 'group' && node.type !== 'module') return false
      if (newRepoProductID && node.product_id !== Number(newRepoProductID)) return false
      if (newRepoSubsystemID && node.subsystem_id !== Number(newRepoSubsystemID)) return false
      return true
    })
  }, [archTree, newRepoProductID, newRepoSubsystemID])

  const parentCandidates = useMemo(() => {
    return archTree.filter(node => {
      if (node.type !== 'subsystem' && node.type !== 'group') return false
      if (newRepoProductID && node.product_id !== Number(newRepoProductID)) return false
      if (newRepoSubsystemID && node.subsystem_id !== Number(newRepoSubsystemID)) return false
      return true
    })
  }, [archTree, newRepoProductID, newRepoSubsystemID])

  const selectedIdsSet = useMemo(
    () => new Set(archBindings.map(b => b.element_id)),
    [archBindings],
  )

  const handleAddArchBinding = (elementId: number) => {
    if (!elementId || selectedIdsSet.has(elementId)) return
    const node = archNodeMap.get(elementId)
    if (!node) return
    onArchBindingsChange(prev => [
      ...prev,
      {
        element_id: node.id,
        subdirectory: node.subdirectory || '',
        build_dir: node.build_dir || '',
        path_snapshot: node.full_path,
        identifier: node.identifier,
        name_cn: node.name_cn,
        type: node.type,
        fd_code: node.fd_code,
      },
    ])
    setPendingPickNodeID('')
    if (node.product_id) {
      onRepoProductIDChange(node.product_id)
    }
    if (node.subsystem_id) {
      onRepoSubsystemIDChange(node.subsystem_id)
    }
  }

  return (
    <Drawer
      open={open}
      onClose={onClose}
      width="min(680px, 92vw)"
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

            {/* 架构元素强制绑定面板 */}
            <div className="code-mrepo-arch-panel">
              <div className="code-mrepo-arch-panel-header">
                <div className="code-mrepo-arch-panel-title">
                  <Layers size={15} />
                  <span>绑定架构元素</span>
                  <span className="code-mrepo-required">*</span>
                </div>
                <div className="code-mrepo-mode-switch">
                  <button
                    type="button"
                    onClick={() => onArchBindModeChange('existing')}
                    className={`btn btn-small ${archBindMode === 'existing' ? 'btn-primary' : 'btn-secondary'}`}
                  >
                    绑定已有架构元素
                  </button>
                  <button
                    type="button"
                    onClick={() => onArchBindModeChange('create')}
                    className={`btn btn-small ${archBindMode === 'create' ? 'btn-primary' : 'btn-secondary'}`}
                  >
                    同步申报新建节点
                  </button>
                </div>
              </div>

              {/* 辅助筛选：产品与子系统联动过滤 */}
              <div className="code-mrepo-form-grid-2">
                <div className="code-mrepo-field-group">
                  <label className="code-mrepo-label">筛选产品 / 系统</label>
                  <select
                    value={newRepoProductID}
                    onChange={(e) => {
                      const nextProd = e.target.value ? Number(e.target.value) : ''
                      onRepoProductIDChange(nextProd)
                      if (nextProd !== '' && newRepoSubsystemID !== '') {
                        const curSub = systemSubsystems.find(s => s.id === Number(newRepoSubsystemID))
                        if (curSub && curSub.parent_id !== nextProd) {
                          onRepoSubsystemIDChange('')
                        }
                      }
                    }}
                    className="code-mrepo-input"
                  >
                    <option value="">全部产品/系统</option>
                    {systemProducts.map(p => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                </div>

                <div className="code-mrepo-field-group">
                  <label className="code-mrepo-label">筛选子系统</label>
                  <select
                    value={newRepoSubsystemID}
                    onChange={(e) => {
                      const nextSubId = e.target.value ? Number(e.target.value) : ''
                      onRepoSubsystemIDChange(nextSubId)
                      if (nextSubId !== '') {
                        const subObj = systemSubsystems.find(s => s.id === nextSubId)
                        if (subObj?.parent_id && newRepoProductID === '') {
                          onRepoProductIDChange(subObj.parent_id)
                        }
                      }
                    }}
                    className="code-mrepo-input"
                  >
                    <option value="">全部子系统</option>
                    {systemSubsystems
                      .filter(s => !newRepoProductID || s.parent_id === newRepoProductID)
                      .map(s => (
                        <option key={s.id} value={s.id}>
                          {!newRepoProductID && systemProducts.length > 1 && s.product_name
                            ? `[${s.product_name}] ${s.name}`
                            : s.name}
                        </option>
                      ))}
                  </select>
                </div>
              </div>

              {archBindMode === 'existing' ? (
                <>
                  <div className="code-mrepo-field-group">
                    <label className="code-mrepo-label">
                      选择未绑仓的功能组 / 功能模块（支持多选以兼容 Monorepo）
                    </label>
                    <div className="code-mrepo-arch-picker-row">
                      <select
                        value={pendingPickNodeID}
                        onChange={(e) => {
                          const id = e.target.value ? Number(e.target.value) : ''
                          setPendingPickNodeID(id)
                          if (id) {
                            handleAddArchBinding(id)
                          }
                        }}
                        className="code-mrepo-input"
                      >
                        <option value="">请选择并添加架构功能组或模块...</option>
                        {bindableCandidates.map(node => {
                          const disableReason = getArchNodeDisableReason(node)
                          const alreadyPicked = selectedIdsSet.has(node.id)
                          return (
                            <option
                              key={node.id}
                              value={node.id}
                              disabled={Boolean(disableReason) || alreadyPicked}
                            >
                              {node.full_path} [{node.identifier}] ({node.type === 'group' ? '功能组' : '模块'})
                              {disableReason ? ` [${disableReason}]` : alreadyPicked ? ' [已添加]' : ''}
                            </option>
                          )
                        })}
                      </select>
                    </div>
                  </div>

                  {archBindings.length === 0 ? (
                    <div className="code-mrepo-arch-empty">
                      尚未添加任何架构元素；若架构树尚无对应节点，可切换至右上角「同步申报新建节点」。
                    </div>
                  ) : (
                    <div className="code-mrepo-arch-selected-list">
                      {archBindings.map((item, idx) => {
                        const node = archNodeMap.get(item.element_id)
                        const title = node?.full_path || item.path_snapshot || `架构元素 #${item.element_id}`
                        const code = node?.identifier || item.identifier || ''
                        return (
                          <div key={item.element_id} className="code-mrepo-arch-selected-item">
                            <div className="code-mrepo-arch-selected-head">
                              <div className="code-mrepo-arch-selected-title">
                                <span>{title}</span>
                                {code && <span className="code-mrepo-pill code-mrepo-pill--primary">{code}</span>}
                              </div>
                              <button
                                type="button"
                                onClick={() =>
                                  onArchBindingsChange(prev => prev.filter((_, i) => i !== idx))
                                }
                                className="btn btn-secondary btn-small"
                                title="移除此节点"
                              >
                                <Trash2 size={13} />
                              </button>
                            </div>
                            <div className="code-mrepo-form-grid-2">
                              <input
                                type="text"
                                placeholder="代码子目录（可选，如 src/auth）"
                                value={item.subdirectory || ''}
                                onChange={(e) => {
                                  const val = e.target.value
                                  onArchBindingsChange(prev =>
                                    prev.map((row, i) => (i === idx ? { ...row, subdirectory: val } : row)),
                                  )
                                }}
                                className="code-mrepo-input"
                              />
                              <input
                                type="text"
                                placeholder="构建目录（可选，如 build/auth）"
                                value={item.build_dir || ''}
                                onChange={(e) => {
                                  const val = e.target.value
                                  onArchBindingsChange(prev =>
                                    prev.map((row, i) => (i === idx ? { ...row, build_dir: val } : row)),
                                  )
                                }}
                                className="code-mrepo-input"
                              />
                            </div>
                          </div>
                        )
                      })}
                    </div>
                  )}
                </>
              ) : (
                <div className="code-mrepo-arch-create-grid">
                  <div className="code-mrepo-form-grid-2">
                    <div className="code-mrepo-field-group">
                      <label className="code-mrepo-label">
                        父级节点（子系统 / 功能组） <span className="code-mrepo-required">*</span>
                      </label>
                      <select
                        required
                        value={archCreateSpec.parent_id || ''}
                        onChange={(e) => {
                          const pid = e.target.value ? Number(e.target.value) : 0
                          onArchCreateSpecChange(prev => ({ ...prev, parent_id: pid }))
                          const pNode = pid ? archNodeMap.get(pid) : undefined
                          if (pNode?.product_id) onRepoProductIDChange(pNode.product_id)
                          if (pNode?.subsystem_id) onRepoSubsystemIDChange(pNode.subsystem_id)
                        }}
                        className="code-mrepo-input"
                      >
                        <option value="">请选择父级架构节点...</option>
                        {parentCandidates.map(p => (
                          <option key={p.id} value={p.id}>
                            {p.full_path} [{p.identifier}] ({p.type === 'subsystem' ? '子系统' : '功能组'})
                          </option>
                        ))}
                      </select>
                    </div>

                    <div className="code-mrepo-field-group">
                      <label className="code-mrepo-label">
                        新建节点类型 <span className="code-mrepo-required">*</span>
                      </label>
                      <select
                        value={archCreateSpec.type}
                        onChange={(e) =>
                          onArchCreateSpecChange(prev => ({ ...prev, type: e.target.value }))
                        }
                        className="code-mrepo-input"
                      >
                        <option value="module">功能模块 (module)</option>
                        <option value="group">功能组 (group)</option>
                      </select>
                    </div>
                  </div>

                  <div className="code-mrepo-form-grid-2">
                    <div className="code-mrepo-field-group">
                      <label className="code-mrepo-label">
                        节点标识 (Identifier) <span className="code-mrepo-required">*</span>
                      </label>
                      <input
                        type="text"
                        required
                        placeholder="大写字母/数字/下划线，如 MOD_AUTH"
                        value={archCreateSpec.identifier}
                        onChange={(e) =>
                          onArchCreateSpecChange(prev => ({
                            ...prev,
                            identifier: e.target.value.toUpperCase(),
                          }))
                        }
                        className="code-mrepo-input"
                      />
                    </div>

                    <div className="code-mrepo-field-group">
                      <label className="code-mrepo-label">所属 FD（可选）</label>
                      <input
                        type="text"
                        placeholder="例如 FD0102"
                        value={archCreateSpec.fd_code || ''}
                        onChange={(e) =>
                          onArchCreateSpecChange(prev => ({
                            ...prev,
                            fd_code: e.target.value.toUpperCase(),
                          }))
                        }
                        className="code-mrepo-input"
                      />
                    </div>
                  </div>

                  <div className="code-mrepo-form-grid-2">
                    <div className="code-mrepo-field-group">
                      <label className="code-mrepo-label">
                        中文名称 <span className="code-mrepo-required">*</span>
                      </label>
                      <input
                        type="text"
                        required
                        placeholder="例如：统一认证模块"
                        value={archCreateSpec.name_cn}
                        onChange={(e) =>
                          onArchCreateSpecChange(prev => ({ ...prev, name_cn: e.target.value }))
                        }
                        className="code-mrepo-input"
                      />
                    </div>

                    <div className="code-mrepo-field-group">
                      <label className="code-mrepo-label">
                        英文名称 <span className="code-mrepo-required">*</span>
                      </label>
                      <input
                        type="text"
                        required
                        placeholder="例如：Auth Module"
                        value={archCreateSpec.name_en}
                        onChange={(e) =>
                          onArchCreateSpecChange(prev => ({ ...prev, name_en: e.target.value }))
                        }
                        className="code-mrepo-input"
                      />
                    </div>
                  </div>

                  <div className="code-mrepo-form-grid-2">
                    <div className="code-mrepo-field-group">
                      <label className="code-mrepo-label">代码子目录（可选）</label>
                      <input
                        type="text"
                        placeholder="如 src/auth"
                        value={archCreateSpec.subdirectory || ''}
                        onChange={(e) =>
                          onArchCreateSpecChange(prev => ({ ...prev, subdirectory: e.target.value }))
                        }
                        className="code-mrepo-input"
                      />
                    </div>

                    <div className="code-mrepo-field-group">
                      <label className="code-mrepo-label">构建目录（可选）</label>
                      <input
                        type="text"
                        placeholder="如 build/auth"
                        value={archCreateSpec.build_dir || ''}
                        onChange={(e) =>
                          onArchCreateSpecChange(prev => ({ ...prev, build_dir: e.target.value }))
                        }
                        className="code-mrepo-input"
                      />
                    </div>
                  </div>
                </div>
              )}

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
