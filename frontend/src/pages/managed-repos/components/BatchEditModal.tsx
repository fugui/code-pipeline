import React from 'react'
import { DepartmentTreeSelect, Drawer, type Department } from '@code/common'
import type { BatchEditManagedRepoForm } from '../../../utils/managedRepoLinkage'
import {
  EDIT_LANGUAGE_OPTIONS,
  MACHINE_TYPE_OPTIONS,
  type SystemProductOption,
  type SystemSubsystemOption,
  type SystemUserOption,
} from '../types'

export interface BatchEditModalProps {
  open: boolean
  selectedCount: number
  batchProductID: number | ''
  batchEditForm: BatchEditManagedRepoForm
  isSavingBatchEdit: boolean
  systemUsers: SystemUserOption[]
  systemDepartments: Department[]
  systemProducts: SystemProductOption[]
  systemSubsystems: SystemSubsystemOption[]
  onClose: () => void
  onBatchProductIDChange: (val: number | '') => void
  onBatchEditFormChange: React.Dispatch<React.SetStateAction<BatchEditManagedRepoForm>>
  onSubmit: (e: React.FormEvent) => void
}

export const BatchEditModal: React.FC<BatchEditModalProps> = ({
  open,
  selectedCount,
  batchProductID,
  batchEditForm,
  isSavingBatchEdit,
  systemUsers,
  systemDepartments,
  systemProducts,
  systemSubsystems,
  onClose,
  onBatchProductIDChange,
  onBatchEditFormChange,
  onSubmit,
}) => {
  return (
    <Drawer
      open={open}
      onClose={onClose}
      title={`批量编辑元数据 (${selectedCount} 个代码仓)`}
      subtitle="仅对勾选“启用修改”的字段执行覆盖更新，未勾选字段保持原值"
      width="min(620px, 92vw)"
      footer={
        <div className="code-mrepo-drawer-footer">
          <button
            type="button"
            onClick={onClose}
            disabled={isSavingBatchEdit}
            className="btn btn-secondary"
          >
            取消
          </button>
          <button
            type="submit"
            form="managed-repo-batch-edit-form"
            disabled={isSavingBatchEdit}
            className="btn btn-primary"
          >
            {isSavingBatchEdit ? '批量保存中...' : '确认批量更新'}
          </button>
        </div>
      }
    >
      <form
        id="managed-repo-batch-edit-form"
        onSubmit={onSubmit}
        className="code-mrepo-form--batch"
      >
        {/* 责任人 */}
        <div className="code-mrepo-drawer-card code-mrepo-batch-card">
          <label className="code-mrepo-batch-toggle">
            <input
              type="checkbox"
              checked={batchEditForm.enabled.owner_id}
              onChange={(e) =>
                onBatchEditFormChange(prev => ({
                  ...prev,
                  enabled: { ...prev.enabled, owner_id: e.target.checked },
                }))
              }
            />
            <span>启用修改：项目责任人</span>
          </label>
          {batchEditForm.enabled.owner_id && (
            <select
              required
              value={batchEditForm.owner_id}
              onChange={(e) =>
                onBatchEditFormChange(prev => ({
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
          )}
        </div>

        {/* 所属部门 */}
        <div className="code-mrepo-drawer-card code-mrepo-batch-card">
          <label className="code-mrepo-batch-toggle">
            <input
              type="checkbox"
              checked={batchEditForm.enabled.department_id}
              onChange={(e) =>
                onBatchEditFormChange(prev => ({
                  ...prev,
                  enabled: { ...prev.enabled, department_id: e.target.checked },
                }))
              }
            />
            <span>启用修改：所属部门</span>
          </label>
          {batchEditForm.enabled.department_id && (
            <DepartmentTreeSelect
              departments={systemDepartments}
              value={batchEditForm.department_id === '' ? null : batchEditForm.department_id}
              onChange={(val) =>
                onBatchEditFormChange(prev => ({ ...prev, department_id: val ?? '' }))
              }
              placeholder="未分配部门（保留空白表示清空部门）"
              allowClear
            />
          )}
        </div>

        {/* 归属子系统 */}
        <div className="code-mrepo-drawer-card code-mrepo-batch-card">
          <label className="code-mrepo-batch-toggle">
            <input
              type="checkbox"
              checked={batchEditForm.enabled.subsystem_id}
              onChange={(e) =>
                onBatchEditFormChange(prev => ({
                  ...prev,
                  enabled: { ...prev.enabled, subsystem_id: e.target.checked },
                }))
              }
            />
            <span>启用修改：归属子系统</span>
          </label>
          {batchEditForm.enabled.subsystem_id && (
            <div className="code-mrepo-form-grid-2--tight">
              <select
                value={batchProductID}
                onChange={(e) => {
                  const nextProd = e.target.value ? Number(e.target.value) : ''
                  onBatchProductIDChange(nextProd)
                  onBatchEditFormChange(prev => ({ ...prev, subsystem_id: '' }))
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
              <select
                value={batchEditForm.subsystem_id}
                onChange={(e) =>
                  onBatchEditFormChange(prev => ({
                    ...prev,
                    subsystem_id: e.target.value ? Number(e.target.value) : '',
                  }))
                }
                className="code-select w-full"
              >
                <option value="">清空子系统关联</option>
                {systemSubsystems
                  .filter(s => !batchProductID || s.parent_id === batchProductID)
                  .map(s => (
                    <option key={s.id} value={s.id}>
                      {!batchProductID && s.product_name ? `[${s.product_name}] ${s.name}` : s.name}
                    </option>
                  ))}
              </select>
            </div>
          )}
        </div>

        {/* 默认主分支 */}
        <div className="code-mrepo-drawer-card code-mrepo-batch-card">
          <label className="code-mrepo-batch-toggle">
            <input
              type="checkbox"
              checked={batchEditForm.enabled.default_branch}
              onChange={(e) =>
                onBatchEditFormChange(prev => ({
                  ...prev,
                  enabled: { ...prev.enabled, default_branch: e.target.checked },
                }))
              }
            />
            <span>启用修改：主干分支</span>
          </label>
          {batchEditForm.enabled.default_branch && (
            <input
              type="text"
              required
              value={batchEditForm.default_branch}
              onChange={(e) =>
                onBatchEditFormChange(prev => ({ ...prev, default_branch: e.target.value }))
              }
              placeholder="例如 master 或 main"
              className="code-input w-full"
            />
          )}
        </div>

        {/* 编程语言 */}
        <div className="code-mrepo-drawer-card code-mrepo-batch-card">
          <label className="code-mrepo-batch-toggle">
            <input
              type="checkbox"
              checked={batchEditForm.enabled.language}
              onChange={(e) =>
                onBatchEditFormChange(prev => ({
                  ...prev,
                  enabled: { ...prev.enabled, language: e.target.checked },
                }))
              }
            />
            <span>启用修改：主要编程语言</span>
          </label>
          {batchEditForm.enabled.language && (
            <select
              value={batchEditForm.language}
              onChange={(e) =>
                onBatchEditFormChange(prev => ({ ...prev, language: e.target.value }))
              }
              className="code-select w-full"
            >
              {EDIT_LANGUAGE_OPTIONS.map(lang => (
                <option key={lang} value={lang}>
                  {lang}
                </option>
              ))}
            </select>
          )}
        </div>

        {/* 机器类型 */}
        <div className="code-mrepo-drawer-card code-mrepo-batch-card">
          <label className="code-mrepo-batch-toggle">
            <input
              type="checkbox"
              checked={batchEditForm.enabled.machine_type}
              onChange={(e) =>
                onBatchEditFormChange(prev => ({
                  ...prev,
                  enabled: { ...prev.enabled, machine_type: e.target.checked },
                }))
              }
            />
            <span>启用修改：设备 / 架构分类</span>
          </label>
          {batchEditForm.enabled.machine_type && (
            <div className="code-mrepo-machine-row">
              {MACHINE_TYPE_OPTIONS.map(({ code, label }) => {
                const checked = batchEditForm.machine_types.includes(code)
                return (
                  <label key={code} className="code-mrepo-checkbox-label">
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={(e) => {
                        onBatchEditFormChange(prev => ({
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
          )}
        </div>
      </form>
    </Drawer>
  )
}
