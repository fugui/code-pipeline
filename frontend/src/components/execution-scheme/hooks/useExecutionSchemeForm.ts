import React from 'react';
import type { ExecutionScheme, Pipeline, PipelineGroup, Repository } from '../../../types';
import { getSupportedLanguages, listExecutionSchemes, listRepoBranches } from '../../../api';
import {
  computeFormSnapshot,
  extractCustomAttrsAndBuildTypes,
  formatAttrsForCopy,
  generateDefaultSchemeName,
  getRandomDailyBuildTime,
  isReservedAttrKey,
  mergeBatchPasteAttrs,
  mergeCustomAttributes,
  normalizeManualBranches,
  sortBranchOptions,
  updateSelectedBranchsInCustomAttrs,
  validateExecutionSchemeForm,
  type CustomAttrEntry,
} from '../schemeFormUtils';

export interface SchemeRepoCandidate {
  id: number;
  name: string;
  url?: string;
  http_url?: string;
  service_group?: string;
  owner_name?: string;
  code_checker_task_id?: string;
  schemes?: ExecutionScheme[];
}

export interface ExecutionSchemeModalProps {
  isAdmin?: boolean;
  visible: boolean;
  activeScheme: ExecutionScheme | null;
  onChange: (scheme: ExecutionScheme) => void;
  onSave: (e: React.FormEvent) => void;
  onClose: () => void;
  apiBase: string;
  repos: (Repository | SchemeRepoCandidate)[];
  pipelines: Pipeline[];
  pipelineGroups?: PipelineGroup[];
  saving?: boolean;
  saveError?: string | null;
  saveSuccess?: boolean;
  onSuccessClose?: () => void;
}

export interface PipelineGroupWithList extends PipelineGroup {
  pipelineList: Pipeline[];
}

export interface GroupedPipelines {
  groupMap: Map<number, PipelineGroup>;
  groupList: PipelineGroupWithList[];
  unassigned: Pipeline[];
}

export interface UseExecutionSchemeFormResult {
  isView: boolean;
  availableGroups: PipelineGroup[];
  groupedPipelines: GroupedPipelines;
  showAdvancedPipelineSelect: boolean;
  setShowAdvancedPipelineSelect: React.Dispatch<React.SetStateAction<boolean>>;
  selectedRepo: Repository | SchemeRepoCandidate | undefined;
  filterQuery: string;
  loadingBranches: boolean;
  orderedBranches: string[];
  isManualBranchMode: boolean;
  manualBranchText: string;
  supportedLangs: string[];
  baselineLangs: string[];
  isInheritedMode: boolean;
  effectiveLanguageStr: string;
  mrTrigger: boolean;
  dailyBuild: boolean;
  dailyBuildTime: string;
  buildTypes: string[];
  customAttrs: CustomAttrEntry[];
  copied: boolean;
  showPasteModal: boolean;
  pasteContent: string;
  setPasteContent: React.Dispatch<React.SetStateAction<string>>;
  showDiscardConfirm: boolean;
  localError: string | null;
  isFormDirty: boolean;
  handleRequestClose: () => void;
  handleConfirmDiscard: () => void;
  handleCancelDiscard: () => void;
  handleSelectGroup: (groupId: number | undefined) => void;
  handleSelectPipeline: (pipelineId: number | undefined, clearGroupWhenSelected: boolean) => void;
  handleNameChange: (name: string) => void;
  handleToggleManualBranchMode: (checked: boolean) => void;
  handleManualBranchChange: (rawText: string) => void;
  handleToggleBranchCheckbox: (branch: string, checked: boolean) => void;
  handleToggleLanguage: (lang: string, checked: boolean) => void;
  handleTriggerOrTimeChange: (
    newMrTrigger: boolean,
    newDailyBuild: boolean,
    newTime: string,
  ) => void;
  handleBuildTypeChange: (code: string, checked: boolean) => void;
  handleAddAttr: () => void;
  handleUpdateAttrKey: (index: number, key: string) => void;
  handleUpdateAttrValue: (index: number, value: string) => void;
  handleDeleteAttr: (index: number) => void;
  handleCopyAttrs: () => void;
  handleOpenPasteModal: () => void;
  handleClosePasteModal: () => void;
  handlePasteAttrs: () => void;
  handleSubmit: (e: React.FormEvent) => void;
}

function copyTextToClipboard(text: string): Promise<void> {
  if (navigator.clipboard && window.isSecureContext) {
    return navigator.clipboard.writeText(text);
  }
  const textArea = document.createElement('textarea');
  textArea.value = text;
  textArea.className = 'code-scheme-modal-copy-proxy';
  document.body.appendChild(textArea);
  textArea.focus();
  textArea.select();
  return new Promise<void>((resolve, reject) => {
    const successful = document.execCommand('copy');
    textArea.remove();
    if (successful) {
      resolve();
    } else {
      reject(new Error('Copy failed'));
    }
  });
}

export function useExecutionSchemeForm(
  props: ExecutionSchemeModalProps,
): UseExecutionSchemeFormResult {
  const {
    isAdmin = true,
    visible,
    activeScheme,
    onChange,
    onSave,
    onClose,
    apiBase,
    repos,
    pipelines = [],
    pipelineGroups = [],
    saving = false,
    saveSuccess = false,
  } = props;

  const isView = Boolean(activeScheme?.id);
  const [showAdvancedPipelineSelect, setShowAdvancedPipelineSelect] = React.useState(false);
  const [filterQuery, setFilterQuery] = React.useState('');
  const [branches, setBranches] = React.useState<string[]>([]);
  const [loadingBranches, setLoadingBranches] = React.useState(false);
  const [customAttrs, setCustomAttrs] = React.useState<CustomAttrEntry[]>([]);
  const [orderedBranches, setOrderedBranches] = React.useState<string[]>([]);
  const [showPasteModal, setShowPasteModal] = React.useState(false);
  const [showDiscardConfirm, setShowDiscardConfirm] = React.useState(false);
  const [pasteContent, setPasteContent] = React.useState('');
  const [copied, setCopied] = React.useState(false);
  const [localError, setLocalError] = React.useState<string | null>(null);
  const [isManualBranchMode, setIsManualBranchMode] = React.useState(false);
  const [manualBranchText, setManualBranchText] = React.useState('');
  const [supportedLangs, setSupportedLangs] = React.useState<string[]>([]);
  // 基线语言（打开弹窗时已存在/继承的语言），锁定不可移除；新增语言可随时取消
  const [baselineLangs, setBaselineLangs] = React.useState<string[]>([]);
  const [mrTrigger, setMrTrigger] = React.useState(true);
  const [dailyBuild, setDailyBuild] = React.useState(true);
  const [dailyBuildTime, setDailyBuildTime] = React.useState(getRandomDailyBuildTime);
  const [buildTypes, setBuildTypes] = React.useState<string[]>(['SCH']);
  const [searchedRepos, setSearchedRepos] =
    React.useState<(Repository | SchemeRepoCandidate)[]>(repos);
  const [repoExistingSchemes, setRepoExistingSchemes] = React.useState<ExecutionScheme[]>([]);

  const lastCustomAttrsRef = React.useRef('');
  // 打开弹窗时记录的原始编程语言，用于区分"清空已有语言"与"旧方案原本就没有语言"
  const originalLanguagesRef = React.useRef('');
  // 记录 baseline 已初始化的方案标识，避免编辑构建参数触发 effect 重跑时把新增语言误锁
  const baselineInitKeyRef = React.useRef<string>('');
  // 记录初始表单数据快照与用户主动操作标记，用于脏数据检测
  const initialSnapshotRef = React.useRef<string>('');
  const userInteractedRef = React.useRef<boolean>(false);

  // 过滤出物理流水线节点数量大于 0 的有效可用流水线组
  const availableGroups = React.useMemo(() => {
    return pipelineGroups.filter(g => {
      if (typeof g.pipeline_count === 'number') {
        return g.pipeline_count > 0;
      }
      return pipelines.some(p => p.group_id === g.id);
    });
  }, [pipelineGroups, pipelines]);

  // 按照流水线组结构化聚合物理流水线，用于 optgroup 分组与优雅展示
  const groupedPipelines = React.useMemo<GroupedPipelines>(() => {
    const groupMap = new Map<number, PipelineGroup>();
    pipelineGroups.forEach(g => {
      if (g.id) groupMap.set(g.id, g);
    });

    const groupList: PipelineGroupWithList[] = pipelineGroups
      .map(g => ({
        ...g,
        pipelineList: pipelines.filter(p => p.group_id === g.id),
      }))
      .filter(g => g.pipelineList.length > 0);

    const unassigned = pipelines.filter(p => !p.group_id || p.group_id === 0);

    return {
      groupMap,
      groupList,
      unassigned,
    };
  }, [pipelines, pipelineGroups]);

  // 抽屉显隐状态重置
  React.useEffect(() => {
    if (visible) {
      setSearchedRepos(repos);
      setLocalError(null);
      setShowDiscardConfirm(false);
      userInteractedRef.current = false;
    } else {
      initialSnapshotRef.current = '';
      userInteractedRef.current = false;
      setShowDiscardConfirm(false);
      setShowPasteModal(false);
      setPasteContent('');
      setShowAdvancedPipelineSelect(false);
      setIsManualBranchMode(false);
      baselineInitKeyRef.current = '';
      lastCustomAttrsRef.current = '';
      setBaselineLangs([]);
    }
  }, [visible, repos]);

  // 从后端下发可用编程语言候选集（来源为配置 pipeline_system.rule_sets）
  React.useEffect(() => {
    if (!visible) return;
    getSupportedLanguages({ apiBase })
      .then(data => {
        if (data && Array.isArray(data.langs)) {
          setSupportedLangs(data.langs);
        }
      })
      .catch(err => {
        console.error('Failed to fetch supported languages', err);
      });
  }, [visible, apiBase]);

  // 打开抽屉或切换目标方案时，初始化默认值、基线语言、自定义属性与脏检查快照
  React.useEffect(() => {
    if (!visible || !activeScheme) return;

    const baselineKey = activeScheme.id
      ? `id:${activeScheme.id}`
      : `new:${activeScheme.repository_id}`;
    if (baselineInitKeyRef.current !== baselineKey) {
      baselineInitKeyRef.current = baselineKey;
      originalLanguagesRef.current = activeScheme.languages || '';
      setBaselineLangs(
        (activeScheme.languages || '')
          .split(',')
          .map(s => s.trim())
          .filter(Boolean),
      );
    }

    const currentBranchStr = activeScheme.branchs || '';
    setManualBranchText(currentBranchStr);
    const hasWildcardBranch = /[*?]/.test(currentBranchStr);
    if (hasWildcardBranch) {
      setIsManualBranchMode(true);
    }

    const hasMrTrigger =
      Object.prototype.hasOwnProperty.call(activeScheme, 'mr_trigger') &&
      activeScheme.mr_trigger !== null
        ? String(activeScheme.mr_trigger) === 'true'
        : true;
    const hasDailyBuild =
      Object.prototype.hasOwnProperty.call(activeScheme, 'daily_build') &&
      activeScheme.daily_build !== null
        ? String(activeScheme.daily_build) === 'true'
        : true;
    const hasDailyBuildTime = activeScheme.daily_build_time || getRandomDailyBuildTime();

    setMrTrigger(hasMrTrigger);
    setDailyBuild(hasDailyBuild);
    setDailyBuildTime(hasDailyBuildTime);

    let currentCustomAttrs: CustomAttrEntry[] = customAttrs;
    let currentBuildTypes: string[] = buildTypes;

    const parsedAttrs = activeScheme.custom_attributes;
    if (parsedAttrs !== lastCustomAttrsRef.current) {
      lastCustomAttrsRef.current = parsedAttrs || '';
      const extracted = extractCustomAttrsAndBuildTypes(parsedAttrs);
      currentBuildTypes = extracted.buildTypes;
      currentCustomAttrs = extracted.customAttrs;
      setBuildTypes(currentBuildTypes);
      setCustomAttrs(currentCustomAttrs);
    }

    // 原子补齐初始化缺少的基础字段，防止并发 onChange 互相覆盖
    const updatedScheme: ExecutionScheme = { ...activeScheme };
    let needsUpdate = false;

    if (!updatedScheme.id && !updatedScheme.group_id && !updatedScheme.pipeline_id) {
      const defaultMrGroup = availableGroups.find(g => g.group_key === 'mr-gate-default');
      if (defaultMrGroup) {
        updatedScheme.group_id = defaultMrGroup.id;
        needsUpdate = true;
      }
    }

    if (!updatedScheme.id && !updatedScheme.name) {
      const repoObj =
        repos.find(r => r.id === updatedScheme.repository_id) ||
        searchedRepos.find(r => r.id === updatedScheme.repository_id) ||
        updatedScheme.repository;
      const repoName = repoObj ? repoObj.name : filterQuery || 'scheme';
      updatedScheme.name = generateDefaultSchemeName(repoName);
      needsUpdate = true;
    }

    if (
      updatedScheme.mr_trigger === undefined ||
      updatedScheme.daily_build === undefined ||
      updatedScheme.daily_build_time === undefined
    ) {
      updatedScheme.mr_trigger = hasMrTrigger;
      updatedScheme.daily_build = hasDailyBuild;
      updatedScheme.daily_build_time = hasDailyBuildTime;
      needsUpdate = true;
    }

    if (!updatedScheme.id && !updatedScheme.languages) {
      const repoObj =
        repos.find(r => r.id === updatedScheme.repository_id) ||
        searchedRepos.find(r => r.id === updatedScheme.repository_id) ||
        updatedScheme.repository;
      const existingSchemes = (repoObj?.schemes || []).filter(s => s.id);
      const existingWithLangs = existingSchemes.find(s => (s.languages || '').trim());
      const inheritLangs = existingWithLangs?.languages || repoObj?.schemes?.[0]?.languages || '';
      if (inheritLangs) {
        updatedScheme.languages = inheritLangs;
        needsUpdate = true;
        // 继承来的语言同样视为基线（不可移除），与“共享仓库扫描基线”语义保持一致
        originalLanguagesRef.current = inheritLangs;
        setBaselineLangs(
          inheritLangs
            .split(',')
            .map(s => s.trim())
            .filter(Boolean),
        );
      }
    }

    if (needsUpdate) {
      onChange(updatedScheme);
    }

    // 仅在用户尚未开始手动交互时，更新/记录初始基准快照
    if (!userInteractedRef.current) {
      initialSnapshotRef.current = computeFormSnapshot({
        scheme: updatedScheme,
        customAttrs: currentCustomAttrs,
        buildTypes: currentBuildTypes,
        mrTrigger: hasMrTrigger,
        dailyBuild: hasDailyBuild,
        dailyBuildTime: hasDailyBuildTime,
        manualBranchText: currentBranchStr,
        isManualBranchMode: hasWildcardBranch,
      });
    }
  }, [visible, activeScheme?.id, activeScheme?.repository_id, activeScheme?.custom_attributes]);

  // 同步当前仓库名称展示文本
  React.useEffect(() => {
    if (activeScheme && activeScheme.repository_id) {
      const found = repos.find(r => r.id === activeScheme.repository_id) || activeScheme.repository;
      if (found) {
        setFilterQuery(found.name);
      }
    } else if (!activeScheme) {
      setFilterQuery('');
    }
  }, [activeScheme, repos]);

  // 拉取目标仓库远端分支列表
  React.useEffect(() => {
    if (activeScheme && activeScheme.repository_id) {
      setLoadingBranches(true);
      listRepoBranches(activeScheme.repository_id, { apiBase })
        .then(data => {
          setBranches(Array.isArray(data) ? data : []);
        })
        .catch(err => {
          console.error('Failed to fetch branches', err);
          setBranches([]);
        })
        .finally(() => {
          setLoadingBranches(false);
        });
    } else {
      setBranches([]);
    }
  }, [activeScheme?.repository_id, apiBase]);

  // 拉取目标仓库已有执行方案，用于新建态继承共享扫描语言基线
  React.useEffect(() => {
    if (visible && activeScheme && activeScheme.repository_id) {
      listExecutionSchemes({ repository_id: activeScheme.repository_id }, { apiBase })
        .then(data => {
          if (!Array.isArray(data)) return;
          setRepoExistingSchemes(data);
          // 如果是新建方案模式，且当前方案尚未填入语言，且已有方案中存在语言配置，自动继承
          if (!activeScheme.id) {
            const otherSchemes = data.filter(s => s.id !== activeScheme.id);
            const schemeWithLangs = otherSchemes.find(s => (s.languages || '').trim());
            const inheritLangs = schemeWithLangs?.languages || otherSchemes[0]?.languages || '';
            if (inheritLangs && (!activeScheme.languages || activeScheme.languages !== inheritLangs)) {
              const updated: ExecutionScheme = {
                ...activeScheme,
                languages: inheritLangs,
              };
              onChange(updated);
              // 继承来的语言视为基线（不可移除）
              originalLanguagesRef.current = inheritLangs;
              setBaselineLangs(
                inheritLangs
                  .split(',')
                  .map(s => s.trim())
                  .filter(Boolean),
              );
              if (!userInteractedRef.current) {
                initialSnapshotRef.current = computeFormSnapshot({
                  scheme: updated,
                  customAttrs,
                  buildTypes,
                  mrTrigger,
                  dailyBuild,
                  dailyBuildTime,
                  manualBranchText,
                  isManualBranchMode,
                });
              }
            }
          }
        })
        .catch(err => {
          console.error('Failed to fetch repo existing schemes', err);
        });
    } else if (!visible) {
      setRepoExistingSchemes([]);
    }
  }, [visible, activeScheme?.repository_id, activeScheme?.id, apiBase]);

  // 对候选分支排序
  React.useEffect(() => {
    if (activeScheme) {
      setOrderedBranches(sortBranchOptions(branches, activeScheme.branchs));
    } else {
      setOrderedBranches([]);
    }
  }, [branches, visible, activeScheme?.id]);

  // 计算表单是否已被修改（脏数据检测）
  const isFormDirty = React.useMemo(() => {
    if (!visible || !activeScheme || saveSuccess) return false;
    if (!initialSnapshotRef.current) return false;
    const currentSnapshot = computeFormSnapshot({
      scheme: activeScheme,
      customAttrs,
      buildTypes,
      mrTrigger,
      dailyBuild,
      dailyBuildTime,
      manualBranchText,
      isManualBranchMode,
    });
    return currentSnapshot !== initialSnapshotRef.current;
  }, [
    visible,
    activeScheme,
    saveSuccess,
    customAttrs,
    buildTypes,
    mrTrigger,
    dailyBuild,
    dailyBuildTime,
    manualBranchText,
    isManualBranchMode,
  ]);

  const handleRequestClose = React.useCallback(() => {
    if (saving) return;
    // 如果表单已被用户编辑修改且未完成保存，弹出二次确认弹窗
    if (isFormDirty && !saveSuccess) {
      setShowDiscardConfirm(true);
    } else {
      onClose();
    }
  }, [saving, isFormDirty, saveSuccess, onClose]);

  const handleConfirmDiscard = React.useCallback(() => {
    setShowDiscardConfirm(false);
    onClose();
  }, [onClose]);

  const handleCancelDiscard = React.useCallback(() => {
    setShowDiscardConfirm(false);
  }, []);

  // 键盘 Esc 键支持：按图层层级依次关闭
  React.useEffect(() => {
    if (!visible) return;
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' || e.keyCode === 27) {
        if (saving) return;
        if (showDiscardConfirm) {
          setShowDiscardConfirm(false);
          return;
        }
        if (showPasteModal) {
          setShowPasteModal(false);
          return;
        }
        handleRequestClose();
      }
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [visible, saving, showDiscardConfirm, showPasteModal, handleRequestClose]);

  const selectedRepo =
    searchedRepos.find(r => r.id === activeScheme?.repository_id) || activeScheme?.repository;
  const existingRepoSchemes = (selectedRepo?.schemes || []).filter(
    s => s.id && s.id !== activeScheme?.id,
  );
  const allExistingSchemes =
    repoExistingSchemes.length > 0
      ? repoExistingSchemes.filter(s => s.id && s.id !== activeScheme?.id)
      : existingRepoSchemes;
  const existingSchemeWithLangs = allExistingSchemes.find(s => (s.languages || '').trim());
  const existingCheckerTaskId =
    selectedRepo?.code_checker_task_id ||
    allExistingSchemes.find(s => s.code_checker_task_id)?.code_checker_task_id;
  const hasExistingChecker = Boolean(
    existingCheckerTaskId || existingSchemeWithLangs || allExistingSchemes.length > 0,
  );
  const isInheritedMode = !isView ? hasExistingChecker : false;
  const effectiveLanguageStr = isInheritedMode
    ? existingSchemeWithLangs?.languages || activeScheme?.languages || ''
    : activeScheme?.languages || '';

  const updateCustomAttrs = React.useCallback(
    (newList: CustomAttrEntry[], types: string[] = buildTypes) => {
      const cleanList = newList.filter(item => !isReservedAttrKey(item.key));
      setCustomAttrs(cleanList);
      if (!activeScheme) return;
      userInteractedRef.current = true;
      const serialized = mergeCustomAttributes(activeScheme.custom_attributes, cleanList, types);
      lastCustomAttrsRef.current = serialized;
      onChange({
        ...activeScheme,
        custom_attributes: serialized,
        mr_trigger: mrTrigger,
        daily_build: dailyBuild,
        daily_build_time: dailyBuildTime,
      });
    },
    [activeScheme, buildTypes, mrTrigger, dailyBuild, dailyBuildTime, onChange],
  );

  const handleSelectGroup = React.useCallback(
    (groupId: number | undefined) => {
      if (!activeScheme) return;
      userInteractedRef.current = true;
      onChange({
        ...activeScheme,
        group_id: groupId,
        pipeline_id: undefined, // 选组时清空直接指定的流水线
      });
    },
    [activeScheme, onChange],
  );

  const handleSelectPipeline = React.useCallback(
    (pipelineId: number | undefined, clearGroupWhenSelected: boolean) => {
      if (!activeScheme) return;
      userInteractedRef.current = true;
      onChange({
        ...activeScheme,
        pipeline_id: pipelineId,
        group_id: clearGroupWhenSelected
          ? pipelineId
            ? undefined
            : activeScheme.group_id
          : undefined,
      });
    },
    [activeScheme, onChange],
  );

  const handleNameChange = React.useCallback(
    (name: string) => {
      if (!activeScheme) return;
      userInteractedRef.current = true;
      onChange({
        ...activeScheme,
        name,
      });
    },
    [activeScheme, onChange],
  );

  const handleToggleManualBranchMode = React.useCallback(
    (checked: boolean) => {
      setIsManualBranchMode(checked);
      if (checked) {
        setManualBranchText(activeScheme?.branchs || '');
      }
    },
    [activeScheme?.branchs],
  );

  const handleManualBranchChange = React.useCallback(
    (rawText: string) => {
      setManualBranchText(rawText);
      if (!activeScheme) return;
      userInteractedRef.current = true;
      const cleanBranchs = normalizeManualBranches(rawText);
      const serialized = updateSelectedBranchsInCustomAttrs(
        activeScheme.custom_attributes,
        cleanBranchs,
      );
      lastCustomAttrsRef.current = serialized;
      onChange({
        ...activeScheme,
        branchs: cleanBranchs,
        custom_attributes: serialized,
      });
    },
    [activeScheme, onChange],
  );

  const handleToggleBranchCheckbox = React.useCallback(
    (branch: string, checked: boolean) => {
      if (!activeScheme) return;
      userInteractedRef.current = true;
      let current = activeScheme.branchs ? activeScheme.branchs.split(',').filter(Boolean) : [];
      if (checked) {
        if (!current.includes(branch)) {
          current.push(branch);
        }
      } else {
        current = current.filter(x => x !== branch);
      }
      const updatedBranchs = current.join(',');
      setManualBranchText(updatedBranchs);
      const serialized = updateSelectedBranchsInCustomAttrs(
        activeScheme.custom_attributes,
        updatedBranchs,
      );
      lastCustomAttrsRef.current = serialized;
      onChange({
        ...activeScheme,
        branchs: updatedBranchs,
        custom_attributes: serialized,
      });
    },
    [activeScheme, onChange],
  );

  const handleToggleLanguage = React.useCallback(
    (lang: string, checked: boolean) => {
      if (!activeScheme || isInheritedMode) return;
      const baselineUpper = new Set(baselineLangs.map(l => l.toUpperCase()));
      let current = activeScheme.languages
        ? activeScheme.languages
            .split(',')
            .map(s => s.trim())
            .filter(Boolean)
        : [];
      if (checked) {
        if (!current.some(x => x.toUpperCase() === lang.toUpperCase())) {
          current.push(lang);
        }
      } else {
        // 基线语言禁止移除（双重保险：即使 disabled 被绕过也拦截）
        if (baselineUpper.has(lang.toUpperCase())) return;
        current = current.filter(x => x.toUpperCase() !== lang.toUpperCase());
      }
      userInteractedRef.current = true;
      onChange({ ...activeScheme, languages: current.filter(Boolean).join(',') });
    },
    [activeScheme, isInheritedMode, baselineLangs, onChange],
  );

  const handleTriggerOrTimeChange = React.useCallback(
    (newMrTrigger: boolean, newDailyBuild: boolean, newTime: string) => {
      userInteractedRef.current = true;
      setMrTrigger(newMrTrigger);
      setDailyBuild(newDailyBuild);
      setDailyBuildTime(newTime);
      if (localError) setLocalError(null);
      if (!activeScheme) return;

      onChange({
        ...activeScheme,
        mr_trigger: newMrTrigger,
        daily_build: newDailyBuild,
        daily_build_time: newTime,
      });
    },
    [activeScheme, localError, onChange],
  );

  const handleBuildTypeChange = React.useCallback(
    (code: string, checked: boolean) => {
      const newTypes = checked ? [...buildTypes, code] : buildTypes.filter(t => t !== code);
      setBuildTypes(newTypes);
      if (localError) setLocalError(null);
      updateCustomAttrs(customAttrs, newTypes);
    },
    [buildTypes, customAttrs, localError, updateCustomAttrs],
  );

  const handleAddAttr = React.useCallback(() => {
    updateCustomAttrs([...customAttrs, { key: '', value: '' }]);
  }, [customAttrs, updateCustomAttrs]);

  const handleUpdateAttrKey = React.useCallback(
    (index: number, key: string) => {
      const newList = [...customAttrs];
      newList[index] = { ...newList[index], key };
      updateCustomAttrs(newList);
    },
    [customAttrs, updateCustomAttrs],
  );

  const handleUpdateAttrValue = React.useCallback(
    (index: number, value: string) => {
      const newList = [...customAttrs];
      newList[index] = { ...newList[index], value };
      updateCustomAttrs(newList);
    },
    [customAttrs, updateCustomAttrs],
  );

  const handleDeleteAttr = React.useCallback(
    (index: number) => {
      updateCustomAttrs(customAttrs.filter((_, i) => i !== index));
    },
    [customAttrs, updateCustomAttrs],
  );

  const handleCopyAttrs = React.useCallback(() => {
    const textToCopy = formatAttrsForCopy(customAttrs, isAdmin);
    copyTextToClipboard(textToCopy)
      .then(() => {
        setCopied(true);
        setTimeout(() => setCopied(false), 2000);
      })
      .catch(err => {
        console.error('复制参数失败:', err);
      });
  }, [customAttrs, isAdmin]);

  const handleOpenPasteModal = React.useCallback(() => {
    setShowPasteModal(true);
  }, []);

  const handleClosePasteModal = React.useCallback(() => {
    setPasteContent('');
    setShowPasteModal(false);
  }, []);

  const handlePasteAttrs = React.useCallback(() => {
    const merged = mergeBatchPasteAttrs(customAttrs, buildTypes, pasteContent);
    if (merged.hasBuildTypesOverride) {
      setBuildTypes(merged.buildTypes);
      if (localError) setLocalError(null);
    }
    updateCustomAttrs(merged.customAttrs, merged.buildTypes);
    setPasteContent('');
    setShowPasteModal(false);
  }, [customAttrs, buildTypes, pasteContent, localError, updateCustomAttrs]);

  const handleSubmit = React.useCallback(
    (e: React.FormEvent) => {
      e.preventDefault();
      if (!activeScheme) return;
      setLocalError(null);

      const errorMessage = validateExecutionSchemeForm({
        scheme: activeScheme,
        mrTrigger,
        dailyBuild,
        dailyBuildTime,
        buildTypes,
        baselineLangs,
        customAttrs,
      });
      if (errorMessage) {
        setLocalError(errorMessage);
        return;
      }

      onSave(e);
    },
    [
      activeScheme,
      mrTrigger,
      dailyBuild,
      dailyBuildTime,
      buildTypes,
      baselineLangs,
      customAttrs,
      onSave,
    ],
  );

  return {
    isView,
    availableGroups,
    groupedPipelines,
    showAdvancedPipelineSelect,
    setShowAdvancedPipelineSelect,
    selectedRepo,
    filterQuery,
    loadingBranches,
    orderedBranches,
    isManualBranchMode,
    manualBranchText,
    supportedLangs,
    baselineLangs,
    isInheritedMode,
    effectiveLanguageStr,
    mrTrigger,
    dailyBuild,
    dailyBuildTime,
    buildTypes,
    customAttrs,
    copied,
    showPasteModal,
    pasteContent,
    setPasteContent,
    showDiscardConfirm,
    localError,
    isFormDirty,
    handleRequestClose,
    handleConfirmDiscard,
    handleCancelDiscard,
    handleSelectGroup,
    handleSelectPipeline,
    handleNameChange,
    handleToggleManualBranchMode,
    handleManualBranchChange,
    handleToggleBranchCheckbox,
    handleToggleLanguage,
    handleTriggerOrTimeChange,
    handleBuildTypeChange,
    handleAddAttr,
    handleUpdateAttrKey,
    handleUpdateAttrValue,
    handleDeleteAttr,
    handleCopyAttrs,
    handleOpenPasteModal,
    handleClosePasteModal,
    handlePasteAttrs,
    handleSubmit,
  };
}
