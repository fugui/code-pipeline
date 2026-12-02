import React from 'react'
import { Modal } from '@code/common'

export interface AclModalProps {
  open: boolean
  principalType: 'user' | 'user_group'
  principalID: number
  principalName: string
  accessLevel: number
  onClose: () => void
  onPrincipalTypeChange: (val: 'user' | 'user_group') => void
  onPrincipalIDChange: (val: number) => void
  onPrincipalNameChange: (val: string) => void
  onAccessLevelChange: (val: number) => void
  onSubmit: (e: React.FormEvent) => void
}

export const AclModal: React.FC<AclModalProps> = ({
  open,
  principalType,
  principalID,
  principalName,
  accessLevel,
  onClose,
  onPrincipalTypeChange,
  onPrincipalIDChange,
  onPrincipalNameChange,
  onAccessLevelChange,
  onSubmit,
}) => {
  return (
    <Modal open={open} onClose={onClose} title="为被管仓新增成员/群组授权" width="sm" footer={null}>
      <form onSubmit={onSubmit} className="code-mrepo-form">
        <div className="code-mrepo-radio-row--acl">
          <label className="code-mrepo-radio-label">
            <input
              type="radio"
              name="principal_type"
              checked={principalType === 'user'}
              onChange={() => onPrincipalTypeChange('user')}
            />{' '}
            👤 授权给个人
          </label>
          <label className="code-mrepo-radio-label">
            <input
              type="radio"
              name="principal_type"
              checked={principalType === 'user_group'}
              onChange={() => onPrincipalTypeChange('user_group')}
            />{' '}
            👥 授权给外部群组
          </label>
        </div>

        <div className="code-mrepo-field-group">
          <label className="code-mrepo-label">主体系统唯一 ID (Principal ID)</label>
          <input
            type="number"
            required
            placeholder="例如用户或外部群组在系统中的自增 ID"
            value={principalID || ''}
            onChange={(e) => onPrincipalIDChange(Number(e.target.value))}
            className="code-mrepo-input"
          />
        </div>

        <div className="code-mrepo-field-group">
          <label className="code-mrepo-label">主体名称 (Principal Name)</label>
          <input
            type="text"
            required
            placeholder="缓存用于看板展示的名称"
            value={principalName}
            onChange={(e) => onPrincipalNameChange(e.target.value)}
            className="code-mrepo-input"
          />
        </div>

        <div className="code-mrepo-field-group">
          <label className="code-mrepo-label">Git平台授权级别</label>
          <select
            value={accessLevel}
            onChange={(e) => onAccessLevelChange(Number(e.target.value))}
            className="code-mrepo-input"
          >
            <option value={10}>📖 Reporter (只读查看)</option>
            <option value={30}>🛠️ Developer (开发者，允许在受限范围内通过MR提交)</option>
            <option value={50}>👑 Owner (拥有者，拥有最高修改及删除权)</option>
          </select>
        </div>

        <div className="code-mrepo-form-actions">
          <button type="button" onClick={onClose} className="btn btn-secondary">
            取消
          </button>
          <button type="submit" className="btn btn-primary">
            提交授权并同步
          </button>
        </div>
      </form>
    </Modal>
  )
}

export interface CreateBranchModalProps {
  open: boolean
  branchName: string
  branchSource: string
  branchNameError: string
  isCreatingBranch: boolean
  onClose: () => void
  onBranchNameChange: (val: string) => void
  onBranchSourceChange: (val: string) => void
  onBranchNameErrorChange: (val: string) => void
  onSubmit: (e: React.FormEvent) => void
}

export const CreateBranchModal: React.FC<CreateBranchModalProps> = ({
  open,
  branchName,
  branchSource,
  branchNameError,
  isCreatingBranch,
  onClose,
  onBranchNameChange,
  onBranchSourceChange,
  onBranchNameErrorChange,
  onSubmit,
}) => {
  return (
    <Modal open={open} onClose={onClose} title="新建保护 feature 开发分支" width="sm" footer={null}>
      <form onSubmit={onSubmit} className="code-mrepo-form">
        <div className="code-mrepo-field-group">
          <label className="code-mrepo-label">分支名称</label>
          <input
            type="text"
            required
            placeholder="必须以 'feature' 开头，例如 feature/payment"
            value={branchName}
            onChange={(e) => {
              onBranchNameChange(e.target.value)
              if (e.target.value && !e.target.value.startsWith('feature')) {
                onBranchNameErrorChange('警告：必须以 "feature" 前缀开头')
              } else {
                onBranchNameErrorChange('')
              }
            }}
            className="code-mrepo-input"
          />
          {branchNameError && <span className="code-mrepo-error-text">{branchNameError}</span>}
        </div>

        <div className="code-mrepo-field-group">
          <label className="code-mrepo-label">拉取源基线 (Source Ref)</label>
          <input
            type="text"
            required
            placeholder="例如 master 或 main"
            value={branchSource}
            onChange={(e) => onBranchSourceChange(e.target.value)}
            className="code-mrepo-input"
          />
        </div>

        <div className="code-mrepo-form-actions">
          <button type="button" onClick={onClose} className="btn btn-secondary">
            取消
          </button>
          <button
            type="submit"
            disabled={isCreatingBranch || !!branchNameError}
            className="btn btn-primary"
          >
            {isCreatingBranch ? '拉取并锁定中...' : '提交创建'}
          </button>
        </div>
      </form>
    </Modal>
  )
}

export interface UnmergedCleanupModalProps {
  branches: string[] | null
  confirmInput: string
  isCleaningBranches: boolean
  onClose: () => void
  onConfirmInputChange: (val: string) => void
  onConfirm: () => void
}

export const UnmergedCleanupModal: React.FC<UnmergedCleanupModalProps> = ({
  branches,
  confirmInput,
  isCleaningBranches,
  onClose,
  onConfirmInputChange,
  onConfirm,
}) => {
  return (
    <Modal
      open={Boolean(branches)}
      onClose={onClose}
      title="警告：包含未合并的僵尸分支"
      width="md"
      footer={
        <div className="code-mrepo-danger-modal-footer">
          <button type="button" className="btn btn-secondary" onClick={onClose}>
            取消
          </button>
          <button
            type="button"
            className="btn btn-danger"
            disabled={confirmInput !== 'DELETE' || isCleaningBranches}
            onClick={onConfirm}
          >
            确认物理删除
          </button>
        </div>
      }
    >
      <div className="code-mrepo-form--compact">
        <p className="code-mrepo-danger-text">
          要清理的分支中包含【未合并的僵尸分支】！物理删除会导致未合并的代码提交永久丢失。
        </p>
        {branches && (
          <div className="code-mrepo-danger-list">
            <div>待删除分支：</div>
            {branches.slice(0, 5).map(name => (
              <div key={name}>{name}</div>
            ))}
            {branches.length > 5 && <div>... 共 {branches.length} 个分支</div>}
          </div>
        )}
        <div>
          <label className="code-mrepo-danger-label">
            请输入 <strong>DELETE</strong> 以确认进行物理删除：
          </label>
          <input
            type="text"
            value={confirmInput}
            onChange={(e) => onConfirmInputChange(e.target.value)}
            placeholder="请输入 DELETE"
            className="code-input w-full"
          />
        </div>
      </div>
    </Modal>
  )
}
