import React from 'react'
import { Modal } from '@code/common'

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
