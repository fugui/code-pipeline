import React from 'react';
import { Modal } from '@code/common';
import { Check, ClipboardPaste, Copy, Trash2 } from 'lucide-react';
import {
  BUILD_TYPE_OPTIONS,
  isSensitiveParamKey,
  type CustomAttrEntry,
} from '../schemeFormUtils';

export interface BuildTypeSelectorProps {
  buildTypes: string[];
  onBuildTypeChange: (code: string, checked: boolean) => void;
}

export const BuildTypeSelector: React.FC<BuildTypeSelectorProps> = ({
  buildTypes,
  onBuildTypeChange,
}) => {
  return (
    <div className="code-scheme-modal-build-types">
      {BUILD_TYPE_OPTIONS.map(({ code, label }) => (
        <label key={code} className="code-scheme-modal-build-type-item">
          <input
            type="checkbox"
            className="code-scheme-modal-checkbox"
            checked={buildTypes.includes(code)}
            onChange={e => onBuildTypeChange(code, e.target.checked)}
          />
          {label} ({code})
        </label>
      ))}
    </div>
  );
};

export interface CustomAttributesSectionProps {
  isAdmin: boolean;
  customAttrs: CustomAttrEntry[];
  copied: boolean;
  showPasteModal: boolean;
  pasteContent: string;
  onPasteContentChange: (value: string) => void;
  onCopyAttrs: () => void;
  onOpenPasteModal: () => void;
  onClosePasteModal: () => void;
  onConfirmPaste: () => void;
  onAddAttr: () => void;
  onUpdateAttrKey: (index: number, key: string) => void;
  onUpdateAttrValue: (index: number, value: string) => void;
  onDeleteAttr: (index: number) => void;
}

export const CustomAttributesSection: React.FC<CustomAttributesSectionProps> = ({
  isAdmin,
  customAttrs,
  copied,
  showPasteModal,
  pasteContent,
  onPasteContentChange,
  onCopyAttrs,
  onOpenPasteModal,
  onClosePasteModal,
  onConfirmPaste,
  onAddAttr,
  onUpdateAttrKey,
  onUpdateAttrValue,
  onDeleteAttr,
}) => {
  return (
    <div className="code-scheme-modal-attrs-section">
      <div className="code-scheme-modal-attrs-header">
        <label className="code-scheme-modal-label code-scheme-modal-label--inline">构建参数</label>
        <div className="code-scheme-modal-attrs-toolbar">
          <button
            type="button"
            className="btn btn-secondary code-scheme-modal-toolbar-btn"
            onClick={onCopyAttrs}
            title="复制全部参数到剪贴板"
          >
            {copied ? (
              <>
                <Check size={13} className="code-scheme-modal-copied-icon" />
                <span className="code-scheme-modal-copied-text">已复制</span>
              </>
            ) : (
              <>
                <Copy size={13} />
                复制参数
              </>
            )}
          </button>
          {isAdmin && (
            <>
              <button
                type="button"
                className="btn btn-secondary code-scheme-modal-toolbar-btn"
                onClick={onOpenPasteModal}
              >
                <ClipboardPaste size={13} />
                粘贴参数
              </button>
              <button
                type="button"
                className="btn btn-secondary code-scheme-modal-toolbar-btn"
                onClick={onAddAttr}
              >
                + 添加参数
              </button>
            </>
          )}
        </div>
      </div>

      <div className="code-scheme-modal-attrs-table-scroll">
        <div className="code-scheme-modal-attrs-table-inner">
          <table className="code-scheme-modal-attrs-table">
            <thead>
              <tr className="code-scheme-modal-attrs-thead-row">
                <th className="code-scheme-modal-attrs-th code-scheme-modal-attrs-th--name">
                  参数名 (Name)
                </th>
                <th className="code-scheme-modal-attrs-th code-scheme-modal-attrs-th--value">
                  参数值 (Value)
                </th>
                <th className="code-scheme-modal-attrs-th code-scheme-modal-attrs-th--action">
                  操作
                </th>
              </tr>
            </thead>
            <tbody>
              {customAttrs.length === 0 ? (
                <tr>
                  <td colSpan={3} className="code-scheme-modal-attrs-empty">
                    暂无构建参数{isAdmin ? '，点击右上角“添加参数”新增' : ''}
                  </td>
                </tr>
              ) : (
                customAttrs.map((item, index) => {
                  const isSensitive = !isAdmin && isSensitiveParamKey(item.key);
                  const displayValue = isSensitive ? (item.value ? '******' : '') : item.value;

                  return (
                    <tr
                      key={index}
                      className={`code-scheme-modal-attrs-row ${
                        index === customAttrs.length - 1 ? 'code-scheme-modal-attrs-row--last' : ''
                      }`.trim()}
                    >
                      <td className="code-scheme-modal-attrs-td">
                        <input
                          type="text"
                          placeholder="例如: TIMEOUT"
                          value={item.key}
                          disabled={!isAdmin}
                          className="code-scheme-modal-attr-input"
                          onChange={e => onUpdateAttrKey(index, e.target.value)}
                        />
                      </td>
                      <td className="code-scheme-modal-attrs-td">
                        <input
                          type={isSensitive ? 'password' : 'text'}
                          placeholder="例如: 300"
                          value={displayValue}
                          disabled={!isAdmin}
                          className="code-scheme-modal-attr-input"
                          onChange={e => onUpdateAttrValue(index, e.target.value)}
                        />
                      </td>
                      <td className="code-scheme-modal-attrs-td code-scheme-modal-attrs-td--action">
                        {isAdmin && (
                          <button
                            type="button"
                            className="code-scheme-modal-attr-delete-btn"
                            onClick={() => onDeleteAttr(index)}
                            title="删除"
                          >
                            <Trash2 size={15} />
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })
              )}
            </tbody>
          </table>
        </div>
      </div>

      {/* 批量粘贴参数弹窗 */}
      <Modal
        open={showPasteModal}
        onClose={onClosePasteModal}
        title="粘贴参数"
        width={480}
        keyboard={false}
        maskClosable
        destroyOnClose
        footer={
          <div className="code-scheme-modal-submodal-footer">
            <button
              type="button"
              className="btn btn-secondary code-scheme-modal-submodal-btn"
              onClick={onClosePasteModal}
            >
              取消
            </button>
            <button
              type="button"
              className="btn btn-primary code-scheme-modal-submodal-btn"
              onClick={onConfirmPaste}
            >
              导入
            </button>
          </div>
        }
      >
        <div className="code-scheme-modal-paste-body">
          <div className="code-scheme-modal-paste-desc">
            支持解析以等号 <code>=</code> 或冒号 <code>:</code> 分割的键值对，每行一个参数。例如：
            <pre className="code-scheme-modal-paste-example">
              TIMEOUT=300{'\n'}
              ENV: production{'\n'}
              DEBUG=true
            </pre>
          </div>
          <textarea
            placeholder="在此粘贴您的参数..."
            value={pasteContent}
            onChange={e => onPasteContentChange(e.target.value)}
            className="code-scheme-modal-paste-textarea"
            autoFocus
          />
        </div>
      </Modal>
    </div>
  );
};
