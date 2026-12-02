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
      <div className="code-scheme-modal-trigger-box">
        <label className="code-scheme-modal-trigger-check">
          <input
            type="checkbox"
            className="code-scheme-modal-checkbox"
            checked={mrTrigger}
            disabled={!isAdmin}
            onChange={e => onTriggerOrTimeChange(e.target.checked, dailyBuild, dailyBuildTime)}
          />
          MR触发
        </label>

        <div className="code-scheme-modal-daily-group">
          <label className="code-scheme-modal-trigger-check code-scheme-modal-trigger-check--compact">
            <input
              type="checkbox"
              className="code-scheme-modal-checkbox"
              checked={dailyBuild}
              disabled={!isAdmin}
              onChange={e => onTriggerOrTimeChange(mrTrigger, e.target.checked, dailyBuildTime)}
            />
            <span>每日构建</span>
          </label>
          <input
            type="time"
            value={dailyBuildTime}
            disabled={!dailyBuild || !isAdmin}
            className={`code-scheme-modal-time-input ${
              dailyBuild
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
  );
};
