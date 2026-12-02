import React from 'react'
import { Drawer, MemberSearchSelect } from '@code/common'
import { ManagedCommitter } from '../../../types'

export interface CommitterCreateFormData {
  account: string
  role: string
  position_type: string
  user_id: number | ''
}

export interface CommitterFormModalProps {
  apiBase: string
  authFetch: (url: string, options?: RequestInit) => Promise<Response>
  editingCommitter: ManagedCommitter | null
  onChangeEditing: React.Dispatch<React.SetStateAction<ManagedCommitter | null>>
  onCloseEdit: () => void
  onSubmitEdit: () => void
  createFormOpen: boolean
  formData: CommitterCreateFormData
  onChangeCreateForm: React.Dispatch<React.SetStateAction<CommitterCreateFormData>>
  onCloseCreate: () => void
  onSubmitCreate: () => void
}

const deriveAccount = (name: string, employeeId: string): string => {
  const firstLetter = (name.match(/[a-zA-Z]/) || [''])[0].toLowerCase()
  return firstLetter + employeeId
}

export const CommitterFormModal: React.FC<CommitterFormModalProps> = ({
  apiBase,
  authFetch,
  editingCommitter,
  onChangeEditing,
  onCloseEdit,
  onSubmitEdit,
  createFormOpen,
  formData,
  onChangeCreateForm,
  onCloseCreate,
  onSubmitCreate,
}) => {
  return (
    <>
      <Drawer
        open={!!editingCommitter}
        onClose={onCloseEdit}
        title="编辑 Committer"
        width={480}
        footer={
          <>
            <button type="button" className="btn btn-secondary" onClick={onCloseEdit}>
              取消
            </button>
            <button type="button" className="btn btn-primary" onClick={onSubmitEdit}>
              保存
            </button>
          </>
        }
      >
        {editingCommitter && (
          <div className="code-committers-form">
            <div className="code-committers-field">
              <label className="code-committers-field-label">账号 ID</label>
              <input
                type="text"
                className="code-input code-committers-full-input"
                value={editingCommitter.account}
                disabled
              />
            </div>
            <div className="code-committers-field">
              <label className="code-committers-field-label">关联用户</label>
              <MemberSearchSelect
                value={editingCommitter.user_id || ''}
                onChange={(uid, user) => {
                  if (user && user.name && user.employee_id) {
                    const derivedAccount = deriveAccount(user.name, user.employee_id)
                    onChangeEditing((prev) =>
                      prev ? { ...prev, user_id: uid || undefined, account: derivedAccount } : prev,
                    )
                  } else {
                    onChangeEditing((prev) =>
                      prev ? { ...prev, user_id: uid || undefined } : prev,
                    )
                  }
                }}
                fetchFn={authFetch}
                searchEndpoint={`${apiBase}/users`}
                meEndpoint={`${apiBase}/me`}
              />
            </div>
            <div className="code-committers-field">
              <label className="code-committers-field-label">角色</label>
              <input
                type="text"
                className="code-input code-committers-full-input"
                value={editingCommitter.role}
                onChange={(e) =>
                  onChangeEditing((prev) => (prev ? { ...prev, role: e.target.value } : prev))
                }
              />
            </div>
            <div className="code-committers-field">
              <label className="code-committers-field-label">岗位类型</label>
              <input
                type="text"
                className="code-input code-committers-full-input"
                value={editingCommitter.position_type}
                onChange={(e) =>
                  onChangeEditing((prev) =>
                    prev ? { ...prev, position_type: e.target.value } : prev,
                  )
                }
              />
            </div>
          </div>
        )}
      </Drawer>

      <Drawer
        open={createFormOpen}
        onClose={onCloseCreate}
        title="手动任命 Committer"
        width={480}
        footer={
          <>
            <button type="button" className="btn btn-secondary" onClick={onCloseCreate}>
              取消
            </button>
            <button type="button" className="btn btn-primary" onClick={onSubmitCreate}>
              任命
            </button>
          </>
        }
      >
        <div className="code-committers-form">
          <div className="code-committers-field">
            <label className="code-committers-field-label">
              账号 ID <span className="code-committers-required">*</span>
            </label>
            <input
              type="text"
              className="code-input code-committers-full-input"
              placeholder={formData.user_id ? '由关联用户自动生成' : '如 x00017108'}
              value={formData.account}
              disabled={!!formData.user_id}
              onChange={(e) => onChangeCreateForm((prev) => ({ ...prev, account: e.target.value }))}
            />
          </div>
          <div className="code-committers-field">
            <label className="code-committers-field-label">关联用户</label>
            <MemberSearchSelect
              value={formData.user_id}
              onChange={(uid, user) => {
                if (user && user.name && user.employee_id) {
                  const derivedAccount = deriveAccount(user.name, user.employee_id)
                  onChangeCreateForm((prev) => ({ ...prev, user_id: uid, account: derivedAccount }))
                } else {
                  onChangeCreateForm((prev) => ({ ...prev, user_id: uid }))
                }
              }}
              fetchFn={authFetch}
              searchEndpoint={`${apiBase}/users`}
              meEndpoint={`${apiBase}/me`}
            />
          </div>
          <div className="code-committers-field">
            <label className="code-committers-field-label">角色</label>
            <input
              type="text"
              className="code-input code-committers-full-input"
              placeholder="如 Committer"
              value={formData.role}
              onChange={(e) => onChangeCreateForm((prev) => ({ ...prev, role: e.target.value }))}
            />
          </div>
          <div className="code-committers-field">
            <label className="code-committers-field-label">岗位类型</label>
            <input
              type="text"
              className="code-input code-committers-full-input"
              placeholder="如 软件开发"
              value={formData.position_type}
              onChange={(e) =>
                onChangeCreateForm((prev) => ({ ...prev, position_type: e.target.value }))
              }
            />
          </div>
        </div>
      </Drawer>
    </>
  )
}
