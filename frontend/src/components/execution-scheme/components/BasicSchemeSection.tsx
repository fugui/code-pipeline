import React from 'react';
import { ChevronDown, ChevronRight, Sparkles } from 'lucide-react';
import type { ExecutionScheme, Pipeline, PipelineGroup, Repository } from '../../../types';
import type { GroupedPipelines, SchemeRepoCandidate } from '../hooks/useExecutionSchemeForm';

export interface BasicSchemeSectionProps {
  isAdmin: boolean;
  activeScheme: ExecutionScheme;
  pipelines: Pipeline[];
  availableGroups: PipelineGroup[];
  groupedPipelines: GroupedPipelines;
  showAdvancedPipelineSelect: boolean;
  onToggleAdvancedPipelineSelect: () => void;
  onSelectGroup: (groupId: number | undefined) => void;
  onSelectPipeline: (pipelineId: number | undefined, clearGroupWhenSelected: boolean) => void;
  onNameChange: (name: string) => void;
  selectedRepo: Repository | SchemeRepoCandidate | undefined;
  filterQuery: string;
  mrTrigger: boolean;
  isManualBranchMode: boolean;
  manualBranchText: string;
  loadingBranches: boolean;
  orderedBranches: string[];
  onToggleManualBranchMode: (checked: boolean) => void;
  onManualBranchChange: (rawText: string) => void;
  onToggleBranchCheckbox: (branch: string, checked: boolean) => void;
  buildTypeSlot?: React.ReactNode;
  languageRulesSlot?: React.ReactNode;
}

export const BasicSchemeSection: React.FC<BasicSchemeSectionProps> = ({
  isAdmin,
  activeScheme,
  pipelines,
  availableGroups,
  groupedPipelines,
  showAdvancedPipelineSelect,
  onToggleAdvancedPipelineSelect,
  onSelectGroup,
  onSelectPipeline,
  onNameChange,
  selectedRepo,
  filterQuery,
  mrTrigger,
  isManualBranchMode,
  manualBranchText,
  loadingBranches,
  orderedBranches,
  onToggleManualBranchMode,
  onManualBranchChange,
  onToggleBranchCheckbox,
  buildTypeSlot,
  languageRulesSlot,
}) => {
  const matchedPipelineLabel = React.useMemo(() => {
    const matched = pipelines.find(p => p.id === activeScheme.pipeline_id);
    if (matched) {
      const group = matched.group_id ? groupedPipelines.groupMap.get(matched.group_id) : undefined;
      return group ? `${matched.name}  [所属组: ${group.name}]` : `${matched.name}  (独立流水线)`;
    }
    return `流水线 ID: ${activeScheme.pipeline_id}`;
  }, [pipelines, activeScheme.pipeline_id, groupedPipelines.groupMap]);

  const repoDisplayText = activeScheme.id
    ? selectedRepo
      ? `${selectedRepo.name} (${selectedRepo.url})`
      : '未绑定仓库'
    : selectedRepo
      ? selectedRepo.name
      : filterQuery || '未绑定仓库';

  const activeBranches = activeScheme.branchs ? activeScheme.branchs.split(',').filter(Boolean) : [];

  const renderPipelineOptions = () => (
    <>
      {groupedPipelines.groupList.map(group => (
        <optgroup key={group.id} label={`【流水线组】${group.name} (${group.group_key})`}>
          {group.pipelineList.map(p => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </optgroup>
      ))}

      {groupedPipelines.unassigned.length > 0 && (
        <optgroup label="【独立流水线】未归组物理节点">
          {groupedPipelines.unassigned.map(p => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </optgroup>
      )}
    </>
  );

  return (
    <>
      {/* 1. 关联物理流水线 / 流水线组（资源池） */}
      <div className="code-scheme-modal-field">
        <label className="code-scheme-modal-label">
          {activeScheme.id ? '关联物理流水线' : '关联流水线组 (资源池)'}
        </label>
        {activeScheme.id ? (
          <input type="text" value={matchedPipelineLabel} disabled />
        ) : (
          <div className="code-scheme-modal-pipeline-stack">
            {availableGroups.length > 0 ? (
              <div>
                <select
                  value={activeScheme.group_id || ''}
                  onChange={e => {
                    const val = e.target.value ? Number(e.target.value) : undefined;
                    onSelectGroup(val);
                  }}
                >
                  <option value="">-- 请选择流水线组 (推荐自动负载均衡) --</option>
                  {availableGroups.map(g => {
                    const pCount =
                      g.pipeline_count ?? pipelines.filter(p => p.group_id === g.id).length;
                    return (
                      <option key={g.id} value={g.id}>
                        {g.name} ({g.group_key}) - 包含 {pCount} 条物理流水线
                      </option>
                    );
                  })}
                </select>
                <div className="code-scheme-modal-smart-hint">
                  <Sparkles size={13} />
                  <span>
                    智能调度：系统将在创建时自动为您选择该组中方案数最少 (最空闲) 的物理流水线
                  </span>
                </div>
              </div>
            ) : null}

            {/* 高级选项 / 物理流水线选择 */}
            {availableGroups.length > 0 ? (
              <div className="code-scheme-modal-advanced-wrap">
                <button
                  type="button"
                  onClick={onToggleAdvancedPipelineSelect}
                  className="code-scheme-modal-advanced-toggle"
                >
                  {showAdvancedPipelineSelect ? (
                    <ChevronDown size={14} />
                  ) : (
                    <ChevronRight size={14} />
                  )}
                  <span>高级选项：手动指定具体物理流水线节点</span>
                </button>

                {showAdvancedPipelineSelect && (
                  <div className="code-scheme-modal-advanced-box">
                    <label className="code-scheme-modal-advanced-label">
                      指定物理流水线节点{' '}
                      <span className="code-scheme-modal-warning-note">
                        (指定后将精确绑定该物理节点，覆盖组自动调度)
                      </span>
                    </label>
                    <select
                      className="code-scheme-modal-select"
                      value={activeScheme.pipeline_id || ''}
                      onChange={e => {
                        const val = e.target.value ? Number(e.target.value) : undefined;
                        onSelectPipeline(val, true);
                      }}
                    >
                      <option value="">-- 由流水线组自动调度分配 --</option>
                      {renderPipelineOptions()}
                    </select>
                  </div>
                )}
              </div>
            ) : (
              <div>
                <select
                  className="code-scheme-modal-select"
                  value={activeScheme.pipeline_id || ''}
                  onChange={e => {
                    const val = e.target.value ? Number(e.target.value) : undefined;
                    onSelectPipeline(val, false);
                  }}
                >
                  <option value="">-- 请选择要关联的物理流水线 --</option>
                  {renderPipelineOptions()}
                </select>
                <div className="code-scheme-modal-fallback-hint">
                  提示：系统中暂无已关联物理节点的可用流水线组，已自动切换为直接绑定物理流水线。可在“流水线管理”页面按需建组并关联物理节点。
                </div>
              </div>
            )}
          </div>
        )}
      </div>

      {/* 2. 执行方案名称 */}
      <div className="code-scheme-modal-field">
        <div className="code-scheme-modal-label-row">
          <label className="code-scheme-modal-label code-scheme-modal-label--inline">
            执行方案名称 <span className="code-scheme-modal-required">*</span>
          </label>
          <span className="code-scheme-modal-helper-text">
            {activeScheme.id ? '方案唯一标识名称' : '新建时系统已预生成默认名称，可按需修改'}
          </span>
        </div>
        <input
          type="text"
          value={activeScheme.name || ''}
          disabled={!isAdmin}
          placeholder="请输入执行方案名称 (例如: demo_service_a1b2)"
          required
          onChange={e => onNameChange(e.target.value)}
        />
      </div>

      {/* 3. 代码仓 与 构建类型 */}
      <div className="code-scheme-modal-field">
        <div className="code-scheme-modal-label-row">
          <label className="code-scheme-modal-label code-scheme-modal-label--inline">代码仓</label>
          {buildTypeSlot && (
            <label className="code-scheme-modal-label code-scheme-modal-label--inline">
              构建类型 (多选)
            </label>
          )}
        </div>
        <div className="code-scheme-modal-repo-row">
          <div className="code-scheme-modal-repo-input-wrap">
            <input
              type="text"
              value={repoDisplayText}
              disabled
              className="code-scheme-modal-repo-input"
            />
          </div>
          {buildTypeSlot}
        </div>
      </div>

      {/* 4. MR 触发生效分支 与 支持的编程语言 */}
      <div className="code-scheme-modal-two-col">
        <div className="code-scheme-modal-field">
          <div className="code-scheme-modal-section-header">
            <label className="code-scheme-modal-label code-scheme-modal-label--with-tag">
              <span>MR触发生效分支</span>
              {mrTrigger ? (
                <span className="code-scheme-modal-required-tag">* (必选)</span>
              ) : (
                <span className="code-scheme-modal-optional-tag">(可选)</span>
              )}
            </label>
            <label className="code-scheme-modal-manual-toggle">
              <input
                type="checkbox"
                className="code-scheme-modal-checkbox"
                checked={isManualBranchMode}
                disabled={!isAdmin}
                onChange={e => onToggleManualBranchMode(e.target.checked)}
              />
              手动录入 (支持通配符)
            </label>
          </div>

          {isManualBranchMode ? (
            <div>
              <textarea
                value={manualBranchText}
                disabled={!isAdmin}
                placeholder={
                  mrTrigger
                    ? '请输入MR触发生效分支或通配符规则，如: master, develop, feature/* (必填)'
                    : '可选输入生效分支或通配符规则，如: master, develop (可选)'
                }
                className="code-scheme-modal-branch-textarea"
                onChange={e => onManualBranchChange(e.target.value)}
              />
              <div className="code-scheme-modal-branch-tip">
                <span>
                  💡 提示：支持精确名称（如 master）或通配符规则（如 feature/*）。
                  {mrTrigger
                    ? '开启 MR 触发时必须指定生效分支。'
                    : '当前未开启 MR 触发，分支为可选配置。'}
                </span>
              </div>
            </div>
          ) : loadingBranches ? (
            <div className="code-scheme-modal-branch-loading">正在加载分支...</div>
          ) : (
            <div className="code-scheme-modal-branch-list-scroll">
              <div className="code-scheme-modal-branch-list-inner">
                {orderedBranches.length === 0 ? (
                  <span className="code-scheme-modal-branch-empty">
                    暂无分支，请先选择代码仓或勾选“手动录入”
                  </span>
                ) : (
                  orderedBranches.map(branch => {
                    const checked = activeBranches.includes(branch);
                    return (
                      <label key={branch} className="code-scheme-modal-branch-item">
                        <input
                          type="checkbox"
                          className="code-scheme-modal-checkbox"
                          checked={checked}
                          disabled={!isAdmin}
                          onChange={e => onToggleBranchCheckbox(branch, e.target.checked)}
                        />
                        {branch}
                      </label>
                    );
                  })
                )}
              </div>
            </div>
          )}
        </div>

        {languageRulesSlot}
      </div>
    </>
  );
};
