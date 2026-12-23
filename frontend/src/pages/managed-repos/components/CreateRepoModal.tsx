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
  AlertTriangle,
  ArrowRight,
  Info,
  Lock,
  Plus,
  Search,
  X,
} from 'lucide-react'
import {
  checkManagedRepoName,
  type RepoNameCheckResult,
  type RepoNameMatchItem,
} from '../../../api/managedRepos'
import { evaluateRepoNameConflict } from '../../../utils/approvalHelpers'
import type {
  ApprovalArchBindingItem,
  ArchTreeNodeOption,
} from '../../../types'
import {
  CREATE_LANGUAGE_OPTIONS,
  MACHINE_TYPE_OPTIONS,
  isAnyAncestorHidden,
  type CurrentUserInfo,
  type ManagedGroup,
  type SystemUserOption,
} from '../types'
import { parseTagList, toggleTagInString } from '../../../utils/governanceHelpers'
import { ArchBindingPanel } from './ArchBindingPanel'

export interface CreateRepoModalProps {
  open: boolean
  apiBase: string
  token: string
  groups: ManagedGroup[]
  systemUsers: SystemUserOption[]
  systemDepartments: Department[]
  archTree: ArchTreeNodeOption[]
  exemptRepoTags: string[]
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
  archBindMode: 'existing' | 'exempt'
  exemptReason: string
  exemptSyncToBench: boolean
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
  onArchBindModeChange: (val: 'existing' | 'exempt') => void
  onExemptReasonChange: (val: string) => void
  onExemptSyncToBenchChange: (val: boolean) => void
  onArchBindingsChange: React.Dispatch<React.SetStateAction<ApprovalArchBindingItem[]>>
  onRefreshArchTree: () => void
  onOpenExistingRepoForBind: (repo: RepoNameMatchItem) => void
  onNavigateApprovals: () => void
}

export const CreateRepoModal: React.FC<CreateRepoModalProps> = ({
  open,
  apiBase,
  token,
  groups,
  systemUsers,
  systemDepartments,
  archTree,
  exemptRepoTags,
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
  archBindMode,
  exemptReason,
  exemptSyncToBench,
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
  onArchBindModeChange,
  onExemptReasonChange,
  onExemptSyncToBenchChange,
  onArchBindingsChange,
  onRefreshArchTree,
  onOpenExistingRepoForBind,
  onNavigateApprovals,
}) => {
  const currentTagsList = parseTagList(newRepoTags)
  const [nameCheckResult, setNameCheckResult] = useState<RepoNameCheckResult | null>(null)
  const nameCheckSeqRef = useRef(0)

  useEffect(() => {
    const trimmedName = newRepoName.trim()
    if (!open || !trimmedName) {
      nameCheckSeqRef.current += 1
      setNameCheckResult(null)
      return
    }

    const seq = ++nameCheckSeqRef.current
    const timer = window.setTimeout(() => {
      checkManagedRepoName(
        { group_id: newRepoGroup > 0 ? newRepoGroup : undefined, name: trimmedName },
        { apiBase, token },
      )
        .then(res => {
          if (nameCheckSeqRef.current === seq) {
            setNameCheckResult(res)
          }
        })
        .catch(() => {
          if (nameCheckSeqRef.current === seq) {
            setNameCheckResult(null)
          }
        })
    }, 300)

    return () => {
      window.clearTimeout(timer)
    }
  }, [open, newRepoName, newRepoGroup, apiBase, token])

  const nameConflict = useMemo(
    () => evaluateRepoNameConflict(nameCheckResult),
    [nameCheckResult],
  )

  const handleFormSubmit = (e: React.FormEvent) => {
    if (nameConflict.blocksSubmit) {
      e.preventDefault()
      return
    }
    onSubmit(e)
  }

  const toggleExemptTag = (tag: string) => {
    onRepoTagsChange(toggleTagInString(newRepoTags, tag))
  }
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
      width="min(860px, 94vw)"
      title="申请新建被管代码仓"
      subtitle="标准化远程仓库配置、独立审核流程与架构元素强制绑定"
      className="code-mrepo-create-drawer"
    >
      {open && (
        <form onSubmit={handleFormSubmit} className="code-mrepo-create-form">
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

            {nameConflict.kind !== 'none' && (
              <div
                className={`code-mrepo-name-conflict ${
                  nameConflict.kind === 'exists_in_group'
                    ? 'code-mrepo-name-conflict--danger'
                    : nameConflict.kind === 'pending_in_group'
                      ? 'code-mrepo-name-conflict--warning'
                      : 'code-mrepo-name-conflict--info'
                }`}
              >
                <div className="code-mrepo-name-conflict__header">
                  {nameConflict.kind === 'exists_in_other_group' ? (
                    <Info size={16} className="code-mrepo-name-conflict__icon" />
                  ) : (
                    <AlertTriangle size={16} className="code-mrepo-name-conflict__icon" />
                  )}
                  <div className="code-mrepo-name-conflict__body">
                    <div className="code-mrepo-name-conflict__title">{nameConflict.title}</div>
                    <div className="code-mrepo-name-conflict__desc">{nameConflict.description}</div>

                    {nameConflict.kind === 'exists_in_group' && nameConflict.existingRepo && (
                      <div className="code-mrepo-name-conflict__actions">
                        <button
                          type="button"
                          className="btn btn-primary btn-small"
                          onClick={() => onOpenExistingRepoForBind(nameConflict.existingRepo!)}
                        >
                          {nameConflict.existingRepo.is_archived ? '前往该仓查看' : '前往该仓绑定 / 纳管'}
                          <ArrowRight size={13} />
                        </button>
                      </div>
                    )}

                    {nameConflict.kind === 'pending_in_group' && (
                      <div className="code-mrepo-name-conflict__actions">
                        <button
                          type="button"
                          className="btn btn-secondary btn-small"
                          onClick={onNavigateApprovals}
                        >
                          前往审批管理中心
                          <ArrowRight size={13} />
                        </button>
                      </div>
                    )}

                    {nameConflict.kind === 'exists_in_other_group' &&
                      nameConflict.otherGroupMatches &&
                      nameConflict.otherGroupMatches.length > 0 && (
                        <div className="code-mrepo-name-conflict__matches">
                          {nameConflict.otherGroupMatches.slice(0, 3).map(match => (
                            <div key={match.id} className="code-mrepo-name-conflict__match-row">
                              <span className="code-mrepo-name-conflict__match-path">
                                {match.group_full_path ? `${match.group_full_path} / ` : ''}
                                {match.name} (#{match.id})
                                {match.is_archived ? ' · 已归档' : ''}
                              </span>
                              <button
                                type="button"
                                className="btn btn-secondary btn-small"
                                onClick={() => onOpenExistingRepoForBind(match)}
                              >
                                {match.is_archived ? '查看' : '前往绑定 / 纳管'}
                                <ArrowRight size={12} />
                              </button>
                            </div>
                          ))}
                        </div>
                      )}
                  </div>
                </div>
              </div>
            )}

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

            <div className="code-mrepo-field-group">
              <label className="code-mrepo-label">架构绑定策略</label>
              <div className="code-mrepo-radio-row">
                <label className="code-mrepo-radio-label">
                  <input
                    type="radio"
                    name="archBindMode"
                    value="existing"
                    checked={archBindMode === 'existing'}
                    onChange={() => onArchBindModeChange('existing')}
                  />
                  <span className="code-mrepo-radio-main">绑定已有架构元素</span>
                  <span className="code-mrepo-radio-sub">(标准业务仓推荐)</span>
                </label>
                <label className="code-mrepo-radio-label">
                  <input
                    type="radio"
                    name="archBindMode"
                    value="exempt"
                    checked={archBindMode === 'exempt'}
                    onChange={() => onArchBindModeChange('exempt')}
                  />
                  <span className="code-mrepo-radio-main">公共 / 工具 / 验证仓豁免绑定</span>
                  <span className="code-mrepo-radio-sub">(免绑架构元素)</span>
                </label>
              </div>
            </div>

            {archBindMode === 'exempt' ? (
              <div className="code-mrepo-drawer-card">
                <div className="code-mrepo-field-group">
                  <label className="code-mrepo-label">
                    选择标准豁免标签（至少选 1 项，同步写入 TAG） <span className="code-mrepo-required">*</span>
                  </label>
                  <div className="code-mrepo-machine-box">
                    {exemptRepoTags.map(tag => {
                      const active = currentTagsList.some(t => t.toLowerCase() === tag.toLowerCase())
                      return (
                        <button
                          key={tag}
                          type="button"
                          onClick={() => toggleExemptTag(tag)}
                          className={`btn btn-small ${active ? 'btn-primary' : 'btn-secondary'}`}
                        >
                          {tag}
                        </button>
                      )
                    })}
                  </div>
                </div>
                <div className="code-mrepo-field-group">
                  <label className="code-mrepo-label">
                    公共 / 工具 / 验证仓豁免理由 <span className="code-mrepo-required">*</span>
                  </label>
                  <textarea
                    rows={2}
                    required
                    placeholder="请说明仓库用途（例如：跨子系统公共库 / 构建脚本 / 接口定义 / 文档仓，不强绑具体 FG/FM）"
                    value={exemptReason}
                    onChange={e => onExemptReasonChange(e.target.value)}
                    className="code-mrepo-textarea"
                  />
                </div>
                <label className="code-mrepo-drawer-card code-mrepo-sync-card">
                  <input
                    type="checkbox"
                    checked={exemptSyncToBench}
                    onChange={(e) => onExemptSyncToBenchChange(e.target.checked)}
                    className="code-mrepo-checkbox-auto"
                  />
                  <div className="code-mrepo-sync-card-text">
                    <span className="code-mrepo-sync-card-title">
                      同时同步纳管至 CodeBench 共享台账（推荐）
                    </span>
                    <span className="code-mrepo-sync-card-desc">
                      无需绑定架构元素，纳管后可用于 CodeShield 安全扫描与台账检索
                    </span>
                  </div>
                </label>
              </div>
            ) : (
              /* 架构元素强制绑定面板（树状选择父级 + 直接下级单表行内编辑 Path） */
              <ArchBindingPanel
                archTree={archTree}
                archBindings={archBindings}
                onArchBindingsChange={onArchBindingsChange}
                onRefreshArchTree={onRefreshArchTree}
                showArchManageLink
                clearBindingsOnParentChange
                resetKey={open}
                onParentChange={(_parentId, node) => {
                  onRepoProductIDChange(node?.product_id ?? '')
                  onRepoSubsystemIDChange(node?.subsystem_id ?? '')
                }}
              />
            )}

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
                  {archBindMode === 'exempt'
                    ? '工具/验证仓豁免绑定模式：免除 CodeBench 架构绑定'
                    : '强制同步纳管至 CodeBench 共享台账并绑定所选架构元素'}
                </span>
                <span className="code-mrepo-sync-card-desc">
                  {archBindMode === 'exempt'
                    ? '审核核准后将自动创建远程代码仓并保留合规基线看护，后续可随时在详情中发起架构补绑'
                    : '审核核准后将自动完成远程仓库创建、CodeBench 纳管与架构元素原子绑定，不可关闭'}
                </span>
              </div>
            </div>
          </div>

          <div className="code-mrepo-create-footer">
            <button type="button" onClick={onClose} className="btn btn-secondary" disabled={isSubmitting}>
              取消
            </button>
            <button
              type="submit"
              className="btn btn-primary"
              disabled={isSubmitting || nameConflict.blocksSubmit}
              title={nameConflict.blocksSubmit ? nameConflict.title : undefined}
            >
              <Plus size={15} /> {isSubmitting ? '正在提交...' : '提交创建申请'}
            </button>
          </div>
        </form>
      )}
    </Drawer>
  )
}
