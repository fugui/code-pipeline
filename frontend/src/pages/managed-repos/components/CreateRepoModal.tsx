import React, { useRef } from 'react'
import {
  DepartmentTreeSelect,
  Drawer,
  getShortDepartmentPath,
  useOutsideClick,
  type Department,
} from '@code/common'
import { AlertCircle, Search, X } from 'lucide-react'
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
  newRepoSyncToBench: boolean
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
  onRepoSyncToBenchChange: (val: boolean) => void
}

export const CreateRepoModal: React.FC<CreateRepoModalProps> = ({
  open,
  groups,
  systemUsers,
  systemDepartments,
  systemProducts,
  systemSubsystems,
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
  newRepoSyncToBench,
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
  onRepoSyncToBenchChange,
}) => {
  const ownerPickerRef = useRef<HTMLDivElement>(null)
  useOutsideClick(ownerPickerRef, () => onShowOwnerDropdownChange(false))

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

  return (
    <Drawer
      open={open}
      onClose={onClose}
      width="min(640px, 90vw)"
      title="申请新建被管代码仓"
      subtitle="标准化远程仓库配置与安全监控注册"
      className="code-mrepo-create-drawer"
    >
      {open && (
        <form onSubmit={onSubmit} className="code-mrepo-create-form">
          <div className="code-mrepo-create-banner-wrap">
            <div className="code-mrepo-create-banner">
              <div className="code-mrepo-create-banner-inner">
                <AlertCircle size={16} className="code-mrepo-alert-icon" />
                <div>
                  <strong className="code-mrepo-create-banner-title">代码仓创建审批说明：</strong>
                  <div className="code-mrepo-create-banner-desc">
                    代码仓创建一律实行审批制。提交创建申请后，系统将自动生成审批单并转交给团队管理员/审批人。审批核准通过后，系统才会自动在远程 Git 平台拉起物理仓库、初始化主分支（master/main）并配置标准化门禁看护。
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

            {/* 2. 归属与责任人 */}
            <div className="code-mrepo-create-section code-mrepo-create-section--spaced">
              2. 归属与责任人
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

            <div className="code-mrepo-form-grid-2">
              <div className="code-mrepo-field-group">
                <label className="code-mrepo-label">归属产品 / 系统</label>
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
                <label className="code-mrepo-label">
                  归属子系统 <span className="code-mrepo-required">*</span>
                </label>
                <select
                  required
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
                  <option value="">请选择归属子系统...</option>
                  {systemSubsystems
                    .filter(s => !newRepoProductID || s.parent_id === newRepoProductID)
                    .map(s => {
                      const display =
                        !newRepoProductID && systemProducts.length > 1 && s.product_name
                          ? `[${s.product_name}] ${s.name}`
                          : s.name
                      return (
                        <option key={s.id} value={s.id}>
                          {display}
                        </option>
                      )
                    })}
                </select>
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
              <label className="code-mrepo-label">详细描述</label>
              <textarea
                rows={3}
                placeholder="请输入代码仓业务背景、核心职责与维护说明..."
                value={newRepoDescription}
                onChange={(e) => onRepoDescriptionChange(e.target.value)}
                className="code-mrepo-textarea"
              />
            </div>

            <label className="code-mrepo-drawer-card code-mrepo-sync-card">
              <input
                type="checkbox"
                checked={newRepoSyncToBench}
                onChange={(e) => onRepoSyncToBenchChange(e.target.checked)}
                className="code-mrepo-checkbox-auto"
              />
              <div className="code-mrepo-sync-card-text">
                <span className="code-mrepo-sync-card-title">
                  审批核准后自动同步纳管至 CodeBench 共享台账
                </span>
                <span className="code-mrepo-sync-card-desc">
                  推荐开启：同步后可直接关联四级架构模块并参与安全/架构分析
                </span>
              </div>
            </label>
          </div>

          <div className="code-mrepo-create-footer">
            <button type="button" onClick={onClose} className="btn btn-secondary">
              取消
            </button>
            <button type="submit" className="btn btn-primary">
              提交创建申请
            </button>
          </div>
        </form>
      )}
    </Drawer>
  )
}
