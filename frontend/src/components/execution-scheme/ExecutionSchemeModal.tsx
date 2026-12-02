import React from 'react';
import { Drawer, Modal } from '@code/common';
import {
  AlertTriangle,
  Check,
  CheckCircle2,
  Clock,
  FileCode,
  GitBranch,
  GitMerge,
  Layers,
  Loader2,
  RefreshCw,
  SlidersHorizontal,
  X,
  XCircle,
} from 'lucide-react';
import {
  useExecutionSchemeForm,
  type ExecutionSchemeModalProps,
  type SchemeRepoCandidate,
} from './hooks/useExecutionSchemeForm';
import { BasicSchemeSection, BranchRulesField } from './components/BasicSchemeSection';
import { LanguageRulesSection } from './components/LanguageRulesSection';
import { TriggerScheduleSection } from './components/TriggerScheduleSection';
import {
  BuildTypeSelector,
  CustomAttributesSection,
} from './components/CustomAttributesSection';
import './ExecutionSchemeModal.css';

export type { SchemeRepoCandidate, ExecutionSchemeModalProps };

export const ExecutionSchemeModal: React.FC<ExecutionSchemeModalProps> = props => {
  const {
    isAdmin = true,
    visible,
    activeScheme,
    pipelines = [],
    saving = false,
    saveError = null,
    saveSuccess = false,
    onSuccessClose,
  } = props;

  const form = useExecutionSchemeForm(props);

  if (!activeScheme && !visible) {
    return null;
  }

  const drawerSubtitle = activeScheme?.id
    ? activeScheme.name
      ? `方案标识：${activeScheme.name}`
      : '查看或调整当前执行方案配置'
    : form.selectedRepo?.name
      ? `目标代码仓：${form.selectedRepo.name}`
      : '配置流水线资源、触发策略与构建参数';

  return (
    <Drawer
      open={visible && Boolean(activeScheme)}
      onClose={form.handleRequestClose}
      title={activeScheme?.id ? '查看/修改仓库执行方案' : '新增仓库执行方案'}
      subtitle={activeScheme ? drawerSubtitle : undefined}
      width="min(720px, 92vw)"
      maskClosable={false}
      keyboard={false}
      showCloseButton={false}
      className="code-scheme-modal-drawer"
      extra={
        <button
          type="button"
          disabled={saving}
          className={`code-scheme-modal-close-btn ${
            saving ? 'code-scheme-modal-close-btn--disabled' : ''
          }`.trim()}
          onClick={saving ? undefined : form.handleRequestClose}
          title="关闭 (Esc)"
          aria-label="关闭抽屉"
        >
          <X size={16} />
        </button>
      }
    >
      {activeScheme && (
        <form onSubmit={form.handleSubmit} className="code-scheme-modal-form">
          {saving && <SyncProgressOverlay isEdit={form.isView} />}

          <div className="code-scheme-modal-body">
            {/* 1. 基础配置卡片 */}
            <section className="code-scheme-modal-section">
              <div className="code-scheme-modal-section-title">
                <Layers size={14} className="code-scheme-modal-section-icon" />
                <span>基础配置</span>
              </div>
              <BasicSchemeSection
                isAdmin={isAdmin}
                activeScheme={activeScheme}
                pipelines={pipelines}
                availableGroups={form.availableGroups}
                groupedPipelines={form.groupedPipelines}
                showAdvancedPipelineSelect={form.showAdvancedPipelineSelect}
                onToggleAdvancedPipelineSelect={() =>
                  form.setShowAdvancedPipelineSelect(prev => !prev)
                }
                onSelectGroup={form.handleSelectGroup}
                onSelectPipeline={form.handleSelectPipeline}
                onNameChange={form.handleNameChange}
                selectedRepo={form.selectedRepo}
                filterQuery={form.filterQuery}
                buildTypeSlot={
                  <BuildTypeSelector
                    isAdmin={isAdmin}
                    buildTypes={form.buildTypes}
                    onBuildTypeChange={form.handleBuildTypeChange}
                  />
                }
              />
            </section>

            {/* 2. 触发与构建规则卡片 */}
            <section className="code-scheme-modal-section">
              <div className="code-scheme-modal-section-title">
                <SlidersHorizontal size={14} className="code-scheme-modal-section-icon" />
                <span>触发与构建规则</span>
              </div>
              <div className="code-scheme-modal-section-stack">
                <TriggerScheduleSection
                  isAdmin={isAdmin}
                  mrTrigger={form.mrTrigger}
                  dailyBuild={form.dailyBuild}
                  dailyBuildTime={form.dailyBuildTime}
                  onTriggerOrTimeChange={form.handleTriggerOrTimeChange}
                />

                <div className="code-scheme-modal-two-col">
                  <BranchRulesField
                    isAdmin={isAdmin}
                    activeScheme={activeScheme}
                    mrTrigger={form.mrTrigger}
                    isManualBranchMode={form.isManualBranchMode}
                    manualBranchText={form.manualBranchText}
                    loadingBranches={form.loadingBranches}
                    orderedBranches={form.orderedBranches}
                    onToggleManualBranchMode={form.handleToggleManualBranchMode}
                    onManualBranchChange={form.handleManualBranchChange}
                    onToggleBranchCheckbox={form.handleToggleBranchCheckbox}
                  />
                  <LanguageRulesSection
                    isAdmin={isAdmin}
                    isInheritedMode={form.isInheritedMode}
                    effectiveLanguageStr={form.effectiveLanguageStr}
                    supportedLangs={form.supportedLangs}
                    baselineLangs={form.baselineLangs}
                    onToggleLanguage={form.handleToggleLanguage}
                  />
                </div>
              </div>
            </section>

            {/* 3. 构建参数卡片 */}
            <CustomAttributesSection
              isAdmin={isAdmin}
              customAttrs={form.customAttrs}
              copied={form.copied}
              showPasteModal={form.showPasteModal}
              pasteContent={form.pasteContent}
              onPasteContentChange={form.setPasteContent}
              onCopyAttrs={form.handleCopyAttrs}
              onOpenPasteModal={form.handleOpenPasteModal}
              onClosePasteModal={form.handleClosePasteModal}
              onConfirmPaste={form.handlePasteAttrs}
              onAddAttr={form.handleAddAttr}
              onUpdateAttrKey={form.handleUpdateAttrKey}
              onUpdateAttrValue={form.handleUpdateAttrValue}
              onDeleteAttr={form.handleDeleteAttr}
            />
          </div>

          {/* 错误提示条 */}
          {(form.localError || saveError) && (
            <div className="code-scheme-modal-error-bar">
              <XCircle size={16} className="code-scheme-modal-error-icon" />
              <div>
                <div className="code-scheme-modal-error-title">保存失败</div>
                <div className="code-scheme-modal-error-desc">
                  {form.localError || saveError}
                </div>
              </div>
            </div>
          )}

          {/* 底部提交操作栏 */}
          <div className="code-scheme-modal-footer">
            <div className="code-scheme-modal-footer-status">
              {isAdmin && form.isFormDirty && !saving && (
                <span className="code-scheme-modal-dirty-hint">
                  <span className="code-scheme-modal-dirty-dot" />
                  存在未保存的修改
                </span>
              )}
            </div>
            <div className="code-scheme-modal-footer-actions">
              <button
                type="button"
                className="btn btn-secondary"
                onClick={form.handleRequestClose}
                disabled={saving}
              >
                {isAdmin ? '取消' : '关闭'}
              </button>
              {isAdmin && (
                <button
                  type="submit"
                  className={`btn btn-primary code-scheme-modal-submit-btn ${
                    saving ? 'code-scheme-modal-submit-btn--saving' : ''
                  }`.trim()}
                  disabled={saving}
                >
                  {saving ? (
                    <>
                      <Loader2 size={14} className="code-scheme-modal-spin-icon" />
                      {form.isView ? '保存中...' : '创建中...'}
                    </>
                  ) : form.isView ? (
                    '保存修改'
                  ) : (
                    '创建方案'
                  )}
                </button>
              )}
            </div>
          </div>

          {/* 成功浮层横幅 */}
          {saveSuccess && (
            <SuccessBanner isNew={!activeScheme.id} onDone={onSuccessClose} />
          )}

          {/* 放弃未保存修改确认弹窗 */}
          <Modal
            open={form.showDiscardConfirm}
            onClose={form.handleCancelDiscard}
            width="sm"
            keyboard={false}
            maskClosable={false}
            showCloseButton={false}
            destroyOnClose
            className="code-scheme-modal-discard-modal"
            title={
              <div className="code-scheme-modal-discard-header">
                <div className="code-scheme-modal-discard-icon">
                  <AlertTriangle size={20} />
                </div>
                <div>
                  <h4 className="code-scheme-modal-discard-title">放弃未保存的修改？</h4>
                  <p className="code-scheme-modal-discard-subtitle">
                    当前执行方案存在尚未保存的配置变更
                  </p>
                </div>
              </div>
            }
            footer={
              <div className="code-scheme-modal-submodal-footer">
                <button
                  type="button"
                  className="btn btn-secondary code-scheme-modal-discard-btn"
                  onClick={form.handleCancelDiscard}
                >
                  继续编辑
                </button>
                <button
                  type="button"
                  className="btn btn-danger code-scheme-modal-discard-btn"
                  onClick={form.handleConfirmDiscard}
                >
                  放弃修改并退出
                </button>
              </div>
            }
          >
            <div className="code-scheme-modal-discard-body">
              您对执行方案所做的修改尚未保存。如果现在退出，所有已编辑的配置内容将会丢失。确定要放弃修改并退出吗？
            </div>
          </Modal>
        </form>
      )}
    </Drawer>
  );
};

// 三方多步骤同步加载沉浸式浮层组件
const SyncProgressOverlay: React.FC<{ isEdit: boolean }> = ({ isEdit }) => {
  const [seconds, setSeconds] = React.useState(0);

  React.useEffect(() => {
    const timer = window.setInterval(() => {
      setSeconds(s => s + 1);
    }, 1000);
    return () => window.clearInterval(timer);
  }, []);

  // 根据耗时动态流转 3 个阶段
  let currentStep = 1;
  if (seconds >= 4 && seconds < 12) {
    currentStep = 2;
  } else if (seconds >= 12) {
    currentStep = 3;
  }

  let statusDescription = '正在与三方代码检查平台建立关联，初始化代码扫描任务...';
  if (seconds >= 4 && seconds < 12) {
    statusDescription = '正在向远程流水线系统下发方案实体配置与环境变量...';
  } else if (seconds >= 12 && seconds < 20) {
    statusDescription = '正在三方平台同步配置 MR 触发规则与门禁策略...';
  } else if (seconds >= 20) {
    statusDescription = '三方系统正在深度编排处理中，请勿关闭或刷新页面...';
  }

  const steps = [
    {
      step: 1,
      title: '代码检查任务初始化',
      desc: '创建或关联远程多语言代码静态分析任务',
      icon: FileCode,
    },
    {
      step: 2,
      title: isEdit ? '更新远程流水线方案' : '注册远程流水线方案',
      desc: '下发分支规则、构建参数及调度策略',
      icon: GitBranch,
    },
    {
      step: 3,
      title: 'MR 门禁与触发规则绑定',
      desc: '配置代码合并实时卡口与自动化触发联动',
      icon: GitMerge,
    },
  ];

  return (
    <div className="code-scheme-modal-sync-overlay">
      {/* 顶部动态流光渐变进度条 */}
      <div className="code-scheme-modal-sync-streamer" />

      <div className="code-scheme-modal-sync-container">
        {/* 中心旋转光环 Icon */}
        <div className="code-scheme-modal-sync-spinner-box">
          <div className="code-scheme-modal-sync-ring" />
          <div className="code-scheme-modal-sync-glow" />
          <RefreshCw size={24} className="code-scheme-modal-sync-refresh-icon" />
        </div>

        {/* 标题与计时 */}
        <div className="code-scheme-modal-sync-heading">
          <h4 className="code-scheme-modal-sync-title">
            <span>{isEdit ? '正在同步更新执行方案' : '正在同步创建执行方案'}</span>
            <span className="code-scheme-modal-sync-timer">{seconds}s</span>
          </h4>
          <p className="code-scheme-modal-sync-desc">{statusDescription}</p>
        </div>

        {/* 步骤条卡片 */}
        <div className="code-scheme-modal-sync-card">
          {steps.map(item => {
            const isDone = currentStep > item.step;
            const isCurrent = currentStep === item.step;
            const stepState = isDone ? 'done' : isCurrent ? 'current' : 'pending';

            return (
              <div
                key={item.step}
                className={`code-scheme-modal-sync-step code-scheme-modal-sync-step--${stepState}`}
              >
                {/* 状态指示球 */}
                <div
                  className={`code-scheme-modal-sync-indicator code-scheme-modal-sync-indicator--${stepState}`}
                >
                  {isDone ? (
                    <Check size={14} className="code-scheme-modal-sync-check-icon" />
                  ) : isCurrent ? (
                    <Loader2 size={14} className="code-scheme-modal-sync-loader-icon" />
                  ) : (
                    <span className="code-scheme-modal-sync-step-num">{item.step}</span>
                  )}
                </div>

                {/* 步骤文本 */}
                <div className="code-scheme-modal-sync-step-content">
                  <div
                    className={`code-scheme-modal-sync-step-title code-scheme-modal-sync-step-title--${stepState}`}
                  >
                    <span>{item.title}</span>
                    {isCurrent && (
                      <span className="code-scheme-modal-sync-step-running">(进行中...)</span>
                    )}
                  </div>
                  <div className="code-scheme-modal-sync-step-desc">{item.desc}</div>
                </div>
              </div>
            );
          })}
        </div>

        {/* 底部安全防重提示 */}
        <div className="code-scheme-modal-sync-tip">
          <Clock size={13} className="code-scheme-modal-sync-tip-icon" />
          <span>三方平台多步骤通信中，请耐心等待，勿刷新窗口</span>
        </div>
      </div>
    </div>
  );
};

// 成功提示横幅组件
const SuccessBanner: React.FC<{ isNew: boolean; onDone?: () => void }> = ({ isNew, onDone }) => {
  const [closing, setClosing] = React.useState(false);

  React.useEffect(() => {
    const hideTimer = window.setTimeout(() => {
      setClosing(true);
    }, 2200);
    const doneTimer = window.setTimeout(() => {
      onDone?.();
    }, 2550);

    return () => {
      window.clearTimeout(hideTimer);
      window.clearTimeout(doneTimer);
    };
  }, [onDone]);

  return (
    <div
      className={`code-scheme-modal-success-banner ${
        closing ? 'code-scheme-modal-success-banner--closing' : ''
      }`.trim()}
    >
      <div className="code-scheme-modal-success-row">
        <div className="code-scheme-modal-success-icon-wrap">
          <CheckCircle2 size={18} className="code-scheme-modal-success-icon" />
        </div>
        <div>
          <div className="code-scheme-modal-success-title">
            {isNew ? '执行方案已成功创建 🎉' : '执行方案已更新'}
          </div>
          <div className="code-scheme-modal-success-subtitle">即将自动关闭...</div>
        </div>
      </div>
      {/* 倒计时进度条 */}
      <div className="code-scheme-modal-success-track">
        <div className="code-scheme-modal-success-bar" />
      </div>
    </div>
  );
};
