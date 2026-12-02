import React from 'react';
import { HelpCircle, Lock } from 'lucide-react';

export interface LanguageRulesSectionProps {
  isAdmin: boolean;
  isInheritedMode: boolean;
  effectiveLanguageStr: string;
  supportedLangs: string[];
  baselineLangs: string[];
  onToggleLanguage: (lang: string, checked: boolean) => void;
}

export const LanguageRulesSection: React.FC<LanguageRulesSectionProps> = ({
  isAdmin,
  isInheritedMode,
  effectiveLanguageStr,
  supportedLangs,
  baselineLangs,
  onToggleLanguage,
}) => {
  const activeLangs = effectiveLanguageStr
    .split(',')
    .map(s => s.trim())
    .filter(Boolean);

  // 候选项 = 后端下发语言 ∪ 已选语言 ∪ 基线语言，避免历史/配置变更导致已选语言“消失”
  const options = Array.from(new Set([...supportedLangs, ...activeLangs, ...baselineLangs]));
  const baselineUpper = new Set(baselineLangs.map(l => l.toUpperCase()));

  return (
    <div className="code-scheme-modal-field">
      <div className="code-scheme-modal-section-header">
        <label className="code-scheme-modal-label code-scheme-modal-label--with-tag">
          <span>支持的编程语言</span>
        </label>
        {isInheritedMode ? (
          <span
            title="提示：该代码仓已建立静态代码检查任务，所有执行方案共享相同的语言扫描基线。"
            className="code-scheme-modal-inherited-badge"
          >
            <Lock size={10} /> 已继承仓库配置
            <HelpCircle size={11} className="code-scheme-modal-icon-soft" />
          </span>
        ) : (
          <span
            title="已关联静态代码检查任务的语言基线不可移除，仅支持勾选新增其他语言"
            className="code-scheme-modal-lang-hint"
          >
            <span>可新增，不可移除</span>
            <HelpCircle size={11} className="code-scheme-modal-icon-muted" />
          </span>
        )}
      </div>

      <div
        className={`code-scheme-modal-lang-box ${
          isInheritedMode ? 'code-scheme-modal-lang-box--inherited' : ''
        } ${options.length === 0 ? 'code-scheme-modal-lang-box--empty' : ''}`.trim()}
      >
        {options.length === 0 ? (
          <div className="code-scheme-modal-lang-empty">暂无可选语言（未配置 rule_sets）</div>
        ) : (
          <div className="code-scheme-modal-lang-grid">
            {options.map(lang => {
              const checked = activeLangs.some(l => l.toUpperCase() === lang.toUpperCase());
              // 基线语言（打开时已选/继承）锁定不可移除；未选中的语言允许新增（勾选）；
              // 已选中的基线语言不可取消；继承模式/非管理员对未选中项同样禁止操作（防止脚本化修改）
              const isBaseline = baselineUpper.has(lang.toUpperCase());
              const canToggle =
                Boolean(isAdmin) &&
                ((!checked && !isInheritedMode) || (checked && !isBaseline && !isInheritedMode));

              const itemClasses = [
                'code-scheme-modal-lang-item',
                checked ? 'code-scheme-modal-lang-item--checked' : '',
                canToggle
                  ? 'code-scheme-modal-lang-item--interactive'
                  : 'code-scheme-modal-lang-item--locked',
                isInheritedMode && !checked ? 'code-scheme-modal-lang-item--dimmed' : '',
              ]
                .filter(Boolean)
                .join(' ');

              return (
                <label
                  key={lang}
                  title={isBaseline && checked && !isInheritedMode ? '已选中的编程语言不可移除' : undefined}
                  className={itemClasses}
                >
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={!canToggle}
                    className={`code-scheme-modal-checkbox ${
                      canToggle
                        ? 'code-scheme-modal-checkbox--pointer'
                        : 'code-scheme-modal-checkbox--disabled'
                    }`}
                    onChange={e => onToggleLanguage(lang, e.target.checked)}
                  />
                  <span className="code-scheme-modal-lang-name">{lang}</span>
                  {isBaseline && !isInheritedMode && checked && (
                    <Lock size={11} className="code-scheme-modal-lang-lock-icon" />
                  )}
                </label>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
};
