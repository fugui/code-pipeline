import React, { useEffect, useState } from 'react';
import { Modal, useToast } from '@code/common';

export interface RetentionCleanupModalProps {
  open: boolean;
  title: string;
  description: string;
  defaultDays: number;
  cleaning: boolean;
  onClose: () => void;
  onConfirm: (days: number) => void | Promise<void>;
}

/**
 * 通用的按保留天数清理历史记录弹窗（复用 @code/common Modal）
 */
export const RetentionCleanupModal: React.FC<RetentionCleanupModalProps> = ({
  open,
  title,
  description,
  defaultDays,
  cleaning,
  onClose,
  onConfirm,
}) => {
  const { showToast } = useToast();
  const [days, setDays] = useState(defaultDays);

  useEffect(() => {
    if (open) {
      setDays(defaultDays);
    }
  }, [open, defaultDays]);

  const handleConfirm = () => {
    if (!Number.isFinite(days) || days <= 0) {
      showToast('保留天数必须大于 0', 'warning');
      return;
    }
    void onConfirm(Math.floor(days));
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={title}
      width="sm"
      footer={
        <div className="code-mr-hook-modal-footer code-mr-hook-modal-footer--gap">
          <button
            type="button"
            className="btn btn-secondary"
            onClick={onClose}
            disabled={cleaning}
          >
            取消
          </button>
          <button
            type="button"
            className="btn btn-danger"
            onClick={handleConfirm}
            disabled={cleaning}
          >
            {cleaning ? '正在清理...' : '确认执行清理'}
          </button>
        </div>
      }
    >
      <p className="code-mr-hook-clean-desc">{description}</p>
      <div>
        <label className="code-mr-hook-clean-label">保留最近天数：</label>
        <div className="code-mr-hook-clean-input-row">
          <input
            type="number"
            min="1"
            max="3650"
            className="code-input code-mr-hook-clean-input"
            value={days}
            onChange={e => setDays(Math.max(1, parseInt(e.target.value, 10) || 1))}
          />
          <span className="code-mr-hook-clean-unit">天以前的记录将被删除</span>
        </div>
      </div>
    </Modal>
  );
};
