import React from 'react';
import { HelpCircle } from 'lucide-react';

export interface TriggerScheduleSectionProps {
  isAdmin: boolean;
  mrTrigger: boolean;
  dailyBuild: boolean;
  dailyBuildTime: string;
  onTriggerOrTimeChange: (
    newMrTrigger: boolean,
    newDailyBuild: boolean,
    newTime: string,
  ) => void;
}

export const TriggerScheduleSection: React.FC<TriggerScheduleSectionProps> = ({
  isAdmin,
  mrTrigger,
  dailyBuild,
  dailyBuildTime,
  onTriggerOrTimeChange,
}) => {
  return (
    <div className="code-scheme-modal-field">
      <label className="code-scheme-modal-label code-scheme-modal-label--spaced">触发配置</label>
      <div className="code-scheme-modal-trigger-grid">
        <label
          className={`code-scheme-modal-trigger-card ${
            mrTrigger ? 'code-scheme-modal-trigger-card--active' : ''
          } ${!isAdmin ? 'code-scheme-modal-trigger-card--disabled' : ''}`.trim()}
        >
          <input
            type="checkbox"
            className="code-scheme-modal-checkbox"
            checked={mrTrigger}
            disabled={!isAdmin}
            onChange={e => onTriggerOrTimeChange(e.target.checked, dailyBuild, dailyBuildTime)}
          />
          <div className="code-scheme-modal-trigger-text">
            <span className="code-scheme-modal-trigger-name">MR 触发</span>
            <span className="code-scheme-modal-trigger-sub">合并请求自动触发</span>
          </div>
        </label>

        <div
          className={`code-scheme-modal-trigger-card code-scheme-modal-trigger-card--daily ${
            dailyBuild ? 'code-scheme-modal-trigger-card--active' : ''
          }`.trim()}
        >
          <label
            className={`code-scheme-modal-trigger-check code-scheme-modal-trigger-check--compact ${
              !isAdmin ? 'code-scheme-modal-checkbox--disabled' : ''
            }`.trim()}
          >
            <input
              type="checkbox"
              className="code-scheme-modal-checkbox"
              checked={dailyBuild}
              disabled={!isAdmin}
              onChange={e => onTriggerOrTimeChange(mrTrigger, e.target.checked, dailyBuildTime)}
            />
            <span className="code-scheme-modal-trigger-name">每日构建</span>
          </label>
          <div className="code-scheme-modal-daily-controls">
            <input
              type="time"
              value={dailyBuildTime}
              disabled={!dailyBuild || !isAdmin}
              className={`code-input code-scheme-modal-time-input ${
                dailyBuild && isAdmin
                  ? 'code-scheme-modal-time-input--enabled'
                  : 'code-scheme-modal-time-input--disabled'
              }`}
              onChange={e => onTriggerOrTimeChange(mrTrigger, dailyBuild, e.target.value)}
            />
            <span
              className="code-scheme-modal-time-help"
              title="提示：建议将每日构建时间尽量分散错峰设置，避免高峰期并发集中导致资源争抢和流水线概率性构建失败。"
            >
              <HelpCircle size={14} />
            </span>
          </div>
        </div>
      </div>
    </div>
  );
};
