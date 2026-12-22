import React from 'react'
import { DepartmentTreeSelect, Drawer, type Department } from '@code/common'
import { Lock, X } from 'lucide-react'
import type { EditManagedRepoForm } from '../../../utils/managedRepoLinkage'
import { parseTagList, toggleTagInString } from '../../../utils/governanceHelpers'
import {
  EDIT_LANGUAGE_OPTIONS,
  MACHINE_TYPE_OPTIONS,
  type ManagedRepository,
  type SystemProductOption,
  type SystemSubsystemOption,
  type SystemUserOption,
} from '../types'

export interface EditRepoModalProps {
  editingRepo: ManagedRepository | null
  editProductID: number | ''
  editForm: EditManagedRepoForm
  editMemberQuery: string
  isSavingEdit: boolean
  systemUsers: SystemUserOption[]
  systemDepartments: Department[]
  systemProducts: SystemProductOption[]
  systemSubsystems: SystemSubsystemOption[]
  exemptRepoTags: string[]
  onClose: () => void
  onEditProductIDChange: (val: number | '') => void
  onEditFormChange: React.Dispatch<React.SetStateAction<EditManagedRepoForm>>
  onEditMemberQueryChange: (val: string) => void
  onSubmit: (e: React.FormEvent) => void
}

export const EditRepoModal: React.FC<EditRepoModalProps> = ({
  editingRepo,
  editProductID,
  editForm,
  editMemberQuery,
  isSavingEdit,
  systemUsers,
  systemDepartments,
  systemProducts,
  systemSubsystems,
  exemptRepoTags,
  onClose,
  onEditProductIDChange,
  onEditFormChange,
  onEditMemberQueryChange,
  onSubmit,
}) => {
  const editTagList = parseTagList(editForm.tags)
  return (
    <Drawer
      open={!!editingRepo}
      onClose={onClose}
      title={editingRepo ? `编辑代码仓元数据：${editingRepo.name}` : '编辑代码仓元数据'}
      subtitle="以被管仓为权威事实源，开启纳管后保存即单向推送至 CodeBench"
      width="min(680px, 92vw)"
      footer={
        <div className="code-mrepo-drawer-footer">
          <button
            type="button"
            onClick={onClose}
            disabled={isSavingEdit}
            className="btn btn-secondary"
          >
            取消
          </button>
          <button
            type="submit"
            form="managed-repo-edit-form"
            disabled={isSavingEdit}
            className="btn btn-primary"
          >
            {isSavingEdit ? '保存并同步中...' : '保存并同步'}
          </button>
        </div>
      }
    >
      {editingRepo && (
        <form id="managed-repo-edit-form" onSubmit={onSubmit} className="code-mrepo-form">
          <div className="code-mrepo-form-grid-2">
            <div className="code-mrepo-field-group">
              <label className="code-mrepo-field-label">项目责任人 *</label>
              <select
                required
                value={editForm.owner_id}
                onChange={(e) =>
                  onEditFormChange(prev => ({
                    ...prev,
                    owner_id: e.target.value ? Number(e.target.value) : '',
                  }))
                }
                className="code-select w-full"
              >
                <option value="">请选择责任人...</option>
                {systemUsers.map(u => (
                  <option key={u.id} value={u.id}>
                    {u.name} ({u.employee_id || u.username || u.id})
                  </option>
                ))}
              </select>
            </div>

            <div className="code-mrepo-field-group">
              <label className="code-mrepo-field-label">所属部门</label>
              <DepartmentTreeSelect
                departments={systemDepartments}
                value={editForm.department_id === '' ? null : editForm.department_id}
                onChange={(val) => onEditFormChange(prev => ({ ...prev, department_id: val ?? '' }))}
                placeholder="未分配部门（清空将同步清除）"
                allowClear
              />
            </div>
          </div>

          <div className="code-mrepo-form-grid-2">
            <div className="code-mrepo-field-group">
              <label className="code-mrepo-field-label">归属产品 / 系统</label>
              <select
                value={editProductID}
                onChange={(e) => {
                  const nextProd = e.target.value ? Number(e.target.value) : ''
                  onEditProductIDChange(nextProd)
                  if (nextProd !== '' && editForm.subsystem_id !== '') {
                    const curSub = systemSubsystems.find(s => s.id === Number(editForm.subsystem_id))
                    if (curSub && curSub.parent_id !== nextProd) {
                      onEditFormChange(prev => ({ ...prev, subsystem_id: '' }))
                    }
                  }
                }}
                className="code-select w-full"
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
              <label className="code-mrepo-field-label">归属子系统</label>
              <select
                value={editForm.subsystem_id}
                onChange={(e) => {
                  const nextSubId = e.target.value ? Number(e.target.value) : ''
                  onEditFormChange(prev => ({ ...prev, subsystem_id: nextSubId }))
                  if (nextSubId !== '') {
                    const subObj = systemSubsystems.find(s => s.id === nextSubId)
                    if (subObj?.parent_id && editProductID === '') {
                      onEditProductIDChange(subObj.parent_id)
                    }
                  }
                }}
                className="code-select w-full"
              >
                <option value="">未绑定子系统（清空将同步清除）</option>
                {systemSubsystems
                  .filter(s => !editProductID || s.parent_id === editProductID)
                  .map(s => (
                    <option key={s.id} value={s.id}>
                      {!editProductID && s.product_name ? `[${s.product_name}] ${s.name}` : s.name}
                    </option>
                  ))}
              </select>
            </div>
          </div>

          <div className="code-mrepo-form-grid-2">
            <div className="code-mrepo-field-group">
              <label className="code-mrepo-field-label">主干分支 (Default Branch) *</label>
              <input
                required
                type="text"
                value={editForm.default_branch}
                onChange={(e) =>
                  onEditFormChange(prev => ({ ...prev, default_branch: e.target.value }))
                }
                placeholder="例如 master 或 main"
                className="code-input w-full"
              />
            </div>

            <div className="code-mrepo-field-group">
              <label className="code-mrepo-field-label">主要编程语言</label>
              <select
                value={editForm.language}
                onChange={(e) => onEditFormChange(prev => ({ ...prev, language: e.target.value }))}
                className="code-select w-full"
              >
                {EDIT_LANGUAGE_OPTIONS.map(lang => (
                  <option key={lang} value={lang}>
                    {lang}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div className="code-mrepo-field-group">
            <label className="code-mrepo-field-label">设备 / 架构分类（多选）</label>
            <div className="code-mrepo-machine-box code-mrepo-machine-box--edit">
              {MACHINE_TYPE_OPTIONS.map(({ code, label }) => {
                const checked = editForm.machine_types.includes(code)
                return (
                  <label key={code} className="code-mrepo-checkbox-label">
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={(e) => {
                        onEditFormChange(prev => ({
                          ...prev,
                          machine_types: e.target.checked
                            ? [...prev.machine_types, code]
                            : prev.machine_types.filter(t => t !== code),
                        }))
                      }}
                    />
                    <span>{label}</span>
                  </label>
                )
              })}
            </div>
          </div>

          <div className="code-mrepo-field-group">
            <label className="code-mrepo-field-label">TAG（英文逗号隔开）</label>
            <input
              type="text"
              value={editForm.tags}
              onChange={(e) => onEditFormChange(prev => ({ ...prev, tags: e.target.value }))}
              placeholder="例如: core, auth 或点击下方豁免标签快捷添加"
              className="code-input w-full"
            />
            <div className="code-mrepo-hint-text">
              快捷添加标准豁免标签（命中后治理四象限自动识别为「豁免打标」，不计入架构绑定率分母）：
            </div>
            <div className="code-mrepo-machine-box">
              {exemptRepoTags.map(tag => {
                const active = editTagList.some(t => t.toLowerCase() === tag.toLowerCase())
                return (
                  <button
                    key={tag}
                    type="button"
                    onClick={() =>
                      onEditFormChange(prev => ({
                        ...prev,
                        tags: toggleTagInString(prev.tags, tag),
                      }))
                    }
                    className={`btn btn-small ${active ? 'btn-primary' : 'btn-secondary'}`}
                  >
                    {tag}
                  </button>
                )
              })}
            </div>
          </div>

          <div className="code-mrepo-field-group">
            <label className="code-mrepo-field-label">相关人员（抄送巡检报告）</label>
            {editForm.related_members.length > 0 && (
              <div className="code-mrepo-tag-list">
                {editForm.related_members.map(memberKey => {
                  const matchedUser = systemUsers.find(
                    u =>
                      u.employee_id === memberKey ||
                      u.username === memberKey ||
                      String(u.id) === memberKey,
                  )
                  return (
                    <span key={memberKey} className="code-mrepo-member-chip">
                      <span>{matchedUser ? `${matchedUser.name} (${memberKey})` : memberKey}</span>
                      <button
                        type="button"
                        onClick={() =>
                          onEditFormChange(prev => ({
                            ...prev,
                            related_members: prev.related_members.filter(m => m !== memberKey),
                          }))
                        }
                        className="code-mrepo-member-remove"
                        title="移除"
                      >
                        <X size={12} />
                      </button>
                    </span>
                  )
                })}
              </div>
            )}
            <div className="code-mrepo-rel">
              <input
                type="text"
                value={editMemberQuery}
                onChange={(e) => onEditMemberQueryChange(e.target.value)}
                placeholder="输入姓名/工号检索添加相关人员..."
                className="code-input w-full"
              />
              {editMemberQuery.trim() && (
                <div className="code-mrepo-dropdown">
                  {systemUsers
                    .filter(u => {
                      const q = editMemberQuery.trim().toLowerCase()
                      return (
                        u.name.toLowerCase().includes(q) ||
                        (u.username && u.username.toLowerCase().includes(q)) ||
                        (u.employee_id && u.employee_id.toLowerCase().includes(q))
                      )
                    })
                    .slice(0, 20)
                    .map(u => {
                      const key = u.employee_id || u.username || String(u.id)
                      const already = editForm.related_members.includes(key)
                      return (
                        <div
                          key={u.id}
                          onClick={() => {
                            if (!already) {
                              onEditFormChange(prev => ({
                                ...prev,
                                related_members: [...prev.related_members, key],
                              }))
                            }
                            onEditMemberQueryChange('')
                          }}
                          className="code-mrepo-dropdown-item"
                        >
                          <span>
                            {u.name} ({key})
                          </span>
                          <span className="code-mrepo-dropdown-hint">
                            {already ? '已添加' : '点击添加'}
                          </span>
                        </div>
                      )
                    })}
                </div>
              )}
            </div>
          </div>

          <div className="code-mrepo-field-group">
            <label className="code-mrepo-field-label">描述信息</label>
            <textarea
              rows={3}
              value={editForm.description}
              onChange={(e) => onEditFormChange(prev => ({ ...prev, description: e.target.value }))}
              className="code-textarea w-full"
            />
          </div>

          {editingRepo.sync_to_bench ? (
            <label className="code-mrepo-drawer-card code-mrepo-sync-card">
              <input
                type="checkbox"
                checked={editForm.sync_to_bench}
                onChange={(e) =>
                  onEditFormChange(prev => ({ ...prev, sync_to_bench: e.target.checked }))
                }
                className="code-mrepo-checkbox-auto"
              />
              <div className="code-mrepo-sync-card-text">
                <span className="code-mrepo-sync-card-title">同步纳管至 CodeBench 共享台账</span>
                <span className="code-mrepo-sync-card-desc">
                  取消勾选后保存将在 CodeBench 台账中软停用该代码仓（保留历史关联记录）
                </span>
              </div>
            </label>
          ) : (
            <div className="code-mrepo-drawer-card code-mrepo-sync-card code-mrepo-sync-card--locked">
              <Lock size={16} className="code-mrepo-sync-lock-icon" />
              <div className="code-mrepo-sync-card-text">
                <span className="code-mrepo-sync-card-title">尚未纳管至 CodeBench 共享台账</span>
                <span className="code-mrepo-sync-card-desc">
                  请在仓库管控抽屉「台账与架构」中申请绑定架构模块，或提交公共/工具仓豁免纳管审批，通过后将自动纳管
                </span>
              </div>
            </div>
          )}
        </form>
      )}
    </Drawer>
  )
}
