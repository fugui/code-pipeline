export interface BuildParameterItem {
  name?: string;
  value?: string | number | boolean | null;
  [key: string]: unknown;
}

export interface CustomAttributesPayload {
  buildParameters?: BuildParameterItem[];
  [key: string]: unknown;
}

export interface CustomAttrEntry {
  key: string;
  value: string;
}

export interface BuildTypeOption {
  code: string;
  label: string;
}

export const BUILD_TYPE_OPTIONS: readonly BuildTypeOption[] = [
  { code: 'SCH', label: '上位机' },
  { code: 'LCH', label: '下位机' },
  { code: 'DHH', label: '数据机' },
] as const;

export interface SchemeFormLike {
  id?: number;
  name?: string;
  group_id?: number;
  pipeline_id?: number;
  repository_id: number;
  branchs: string;
  languages?: string;
  custom_attributes?: string;
  mr_trigger?: boolean;
  daily_build?: boolean;
  daily_build_time?: string;
}

export interface SchemeValidationInput {
  scheme: SchemeFormLike;
  mrTrigger: boolean;
  dailyBuild: boolean;
  dailyBuildTime: string;
  buildTypes: string[];
  baselineLangs: string[];
  customAttrs: CustomAttrEntry[];
}

export interface FormSnapshotInput {
  scheme: SchemeFormLike | null;
  customAttrs: CustomAttrEntry[];
  buildTypes: string[];
  mrTrigger: boolean;
  dailyBuild: boolean;
  dailyBuildTime: string;
  manualBranchText: string;
  isManualBranchMode: boolean;
}

export interface BatchPasteResult {
  attrs: CustomAttrEntry[];
  pastedBuildTypes: string[] | null;
}

export interface MergedBatchPasteResult {
  customAttrs: CustomAttrEntry[];
  buildTypes: string[];
  hasBuildTypesOverride: boolean;
}

const RESERVED_ATTR_KEYS = new Set([
  'code_checker_task_id',
  'repository',
  'branch',
  'selectedbranchs',
  'languages',
  'codehubtargetrepohttpurl',
  'build_type',
]);

const DAILY_TIME_PATTERN = /^([01]\d|2[0-3]):[0-5]\d$/;

/** 判断构建参数键名是否为系统保留字段（大小写不敏感） */
export function isReservedAttrKey(keyName: string): boolean {
  const normalized = (keyName || '').trim().toLowerCase();
  return RESERVED_ATTR_KEYS.has(normalized);
}

/** 判断构建参数键名是否为敏感字段（非管理员展示时脱敏） */
export function isSensitiveParamKey(key: string): boolean {
  if (!key) return false;
  const lower = key.toLowerCase();
  return (
    lower.includes('password') ||
    lower.includes('passwd') ||
    lower.includes('pwd') ||
    lower.includes('secret')
  );
}

/** 生成 00:00 ~ 07:59 范围内的随机每日构建时间（错峰默认时间） */
export function getRandomDailyBuildTime(randomFn: () => number = Math.random): string {
  const totalMinutes = Math.floor(randomFn() * 480);
  const clamped = Math.max(0, Math.min(479, totalMinutes));
  const hour = Math.floor(clamped / 60);
  const minute = clamped % 60;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(hour)}:${pad(minute)}`;
}

/** 根据代码仓名称生成默认执行方案名（小写字母数字下划线 + 4 位随机十六进制后缀，确保字母开头） */
export function generateDefaultSchemeName(
  repoName: string,
  randomFn: () => number = Math.random,
): string {
  const lastPart = (repoName || 'scheme').split('/').pop() || repoName || 'scheme';
  const cleanRepo = lastPart
    .toLowerCase()
    .replace(/[^a-z0-9_]/g, '_')
    .replace(/_+/g, '_')
    .replace(/^_+|_+$/g, '');

  const rawHex = randomFn().toString(16).substring(2, 6);
  const randomSuffix = rawHex || '0000';
  let result = `${cleanRepo || 'scheme'}_${randomSuffix}`;
  if (!/^[a-zA-Z]/.test(result)) {
    result = `s_${result}`;
  }
  return result;
}

/** 安全解析 custom_attributes JSON 字符串（兼容双重 JSON 字符串化与非对象容错） */
export function parseCustomAttributesPayload(rawStr?: string): CustomAttributesPayload {
  try {
    let parsed: unknown = JSON.parse(rawStr || '{}');
    if (typeof parsed === 'string') {
      try {
        parsed = JSON.parse(parsed);
      } catch {
        // 忽略嵌套 JSON 解析失败
      }
    }
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as CustomAttributesPayload;
    }
  } catch {
    // 忽略非法 JSON 解析失败
  }
  return {};
}

/** 从 custom_attributes 中提取可编辑自定义参数与构建类型列表（缺省回退为 ['SCH']） */
export function extractCustomAttrsAndBuildTypes(rawStr?: string): {
  buildTypes: string[];
  customAttrs: CustomAttrEntry[];
} {
  const parsed = parseCustomAttributesPayload(rawStr);
  const buildParams: BuildParameterItem[] = Array.isArray(parsed.buildParameters)
    ? parsed.buildParameters
    : [];

  const buildTypeParam = buildParams.find(
    item => item.name && String(item.name).trim().toLowerCase() === 'build_type',
  );
  let buildTypes: string[] = ['SCH'];
  if (buildTypeParam && buildTypeParam.value !== undefined && buildTypeParam.value !== null) {
    const codes = String(buildTypeParam.value)
      .split(',')
      .map(s => s.trim())
      .filter(Boolean);
    buildTypes = codes.length > 0 ? codes : ['SCH'];
  }

  const customAttrs = buildParams
    .filter(item => item.name && !isReservedAttrKey(String(item.name)))
    .map(item => ({
      key: String(item.name || '').trim(),
      value: String(item.value !== undefined && item.value !== null ? item.value : ''),
    }));

  return { buildTypes, customAttrs };
}

/** 将自定义构建参数与构建类型合并序列化为 custom_attributes JSON（保留顶层其他属性并过滤系统保留键） */
export function mergeCustomAttributes(
  rawStr: string | undefined,
  customAttrs: CustomAttrEntry[],
  buildTypes: string[],
): string {
  const cleanList = customAttrs.filter(item => !isReservedAttrKey(item.key));
  const parsed = parseCustomAttributesPayload(rawStr);

  const buildParameters: BuildParameterItem[] = cleanList
    .filter(item => item.key.trim())
    .map(item => ({
      name: item.key.trim(),
      value: item.value,
    }));

  // 追加 build_type（多选，逗号分隔 code）
  buildParameters.push({ name: 'build_type', value: buildTypes.join(',') });
  parsed.buildParameters = buildParameters;

  return JSON.stringify(parsed);
}

/** 将选中的分支同步更新至 custom_attributes.buildParameters 中的 selectedBranchs 项 */
export function updateSelectedBranchsInCustomAttrs(
  rawStr: string | undefined,
  branchs: string,
): string {
  const parsed = parseCustomAttributesPayload(rawStr);
  const existingParams: BuildParameterItem[] = Array.isArray(parsed.buildParameters)
    ? parsed.buildParameters
    : [];

  let found = false;
  const nextParams = existingParams.map(item => {
    if (item.name === 'selectedBranchs') {
      found = true;
      return { ...item, value: branchs };
    }
    return item;
  });
  if (!found) {
    nextParams.push({ name: 'selectedBranchs', value: branchs });
  }
  parsed.buildParameters = nextParams;

  return JSON.stringify(parsed);
}

/** 清理手动输入的分支文本（支持换行、英文逗号、中文逗号分隔） */
export function normalizeManualBranches(rawText: string): string {
  return (rawText || '')
    .split(/[\r\n,\uFF0C]+/)
    .map(s => s.trim())
    .filter(Boolean)
    .join(',');
}

/** 对候选分支排序：已勾选 -> master/main -> develop -> fea* -> 字典序 */
export function sortBranchOptions(remoteBranches: string[], activeBranchStr?: string): string[] {
  const activeBranches = activeBranchStr ? activeBranchStr.split(',').filter(Boolean) : [];
  const allOpts = Array.from(new Set([...remoteBranches, ...activeBranches])).filter(Boolean);

  const isMasterOrMain = (name: string) => name === 'master' || name === 'main';
  const isFea = (name: string) => name.toLowerCase().startsWith('fea');

  return allOpts.sort((a, b) => {
    const aChecked = activeBranches.includes(a);
    const bChecked = activeBranches.includes(b);
    if (aChecked && !bChecked) return -1;
    if (!aChecked && bChecked) return 1;

    const aMasterOrMain = isMasterOrMain(a);
    const bMasterOrMain = isMasterOrMain(b);
    if (aMasterOrMain && !bMasterOrMain) return -1;
    if (!aMasterOrMain && bMasterOrMain) return 1;
    if (aMasterOrMain && bMasterOrMain) return a.localeCompare(b);

    const aDevelop = a === 'develop';
    const bDevelop = b === 'develop';
    if (aDevelop && !bDevelop) return -1;
    if (!aDevelop && bDevelop) return 1;
    if (aDevelop && bDevelop) return 0;

    const aFea = isFea(a);
    const bFea = isFea(b);
    if (aFea && !bFea) return -1;
    if (!aFea && bFea) return 1;
    if (aFea && bFea) return a.localeCompare(b);

    return a.localeCompare(b);
  });
}

/** 校验执行方案表单（覆盖创建态与编辑态），通过返回 null，失败返回错误文案 */
export function validateExecutionSchemeForm(input: SchemeValidationInput): string | null {
  const { scheme, mrTrigger, dailyBuild, dailyBuildTime, buildTypes, baselineLangs, customAttrs } =
    input;

  // 0. 校验执行方案名称必填
  if (!scheme.name || !scheme.name.trim()) {
    return '保存失败：执行方案名称 (name) 为必填项，不能为空';
  }

  // 0.2 校验所属代码仓必填
  if (!scheme.repository_id || scheme.repository_id <= 0) {
    return '保存失败：缺少必要的代码仓信息 (repository_id)';
  }

  // 0.4 校验新建时流水线组与物理流水线必选其一
  if (!scheme.id && !scheme.group_id && !scheme.pipeline_id) {
    return '保存失败：请选择关联的流水线组 (推荐) 或指定物理流水线';
  }

  // 0.5 校验 MR 触发分支：仅当开启 MR 触发时要求分支必填
  if (mrTrigger && (!scheme.branchs || !scheme.branchs.trim())) {
    return '保存失败：已开启“MR触发”，请至少选择或手动录入一个生效触发分支 (branchs)';
  }

  // 1. 校验构建类型是否为空
  if (buildTypes.length === 0) {
    return '保存失败：请至少选择一种构建类型 (build_type)';
  }

  // 2. 校验每日构建时间（开启每日构建时时间必填且格式为 HH:MM）
  if (dailyBuild) {
    const trimmedTime = (dailyBuildTime || '').trim();
    if (!trimmedTime) {
      return '保存失败：开启每日构建时，请选择每日构建时间';
    }
    if (!DAILY_TIME_PATTERN.test(trimmedTime)) {
      return '保存失败：每日构建时间格式不正确，请使用 HH:MM 格式 (00:00 - 23:59)';
    }
  }

  // 2.5 校验编程语言：已选中的基线语言不允许被移除（只增不减，与后端一致）；
  // 语言为空的旧方案（历史上未配置语言）允许自由选择后保存
  const currentLangs = (scheme.languages || '')
    .split(',')
    .map(s => s.trim().toUpperCase())
    .filter(Boolean);
  const removedLangs = baselineLangs.filter(l => !currentLangs.includes(l.toUpperCase()));
  if (removedLangs.length > 0) {
    return `保存失败：已选中的编程语言不可移除，请保留: ${removedLangs.join(', ')}`;
  }
  if (baselineLangs.length > 0 && currentLangs.length === 0) {
    return '保存失败：请至少选择一种编程语言';
  }

  // 3. 校验参数名保留字段与重名（系统相同名字的参数只能存在一份）
  const nameCounts = new Map<string, number>();
  for (const item of customAttrs) {
    const keyName = item.key.trim();
    if (!keyName) continue;

    if (isReservedAttrKey(keyName)) {
      return `保存失败：构建参数 "${keyName}" 为系统保留字段，请通过顶层设置选项进行配置`;
    }

    const count = (nameCounts.get(keyName) || 0) + 1;
    if (count > 1) {
      return `保存失败：构建参数中存在重复的参数名 "${keyName}"，系统只允许存在一份`;
    }
    nameCounts.set(keyName, count);
  }

  return null;
}

/** 解析批量粘贴的构建参数文本（支持 KEY=VALUE、KEY: VALUE 与仅 KEY 行；单独提取 build_type） */
export function parseBatchPasteAttrs(pasteContent: string): BatchPasteResult {
  const lines = (pasteContent || '').split('\n');
  const attrs: CustomAttrEntry[] = [];
  let pastedBuildTypes: string[] | null = null;

  lines.forEach(line => {
    const trimmed = line.trim();
    if (!trimmed) return;

    let key = '';
    let value = '';

    const eqIdx = trimmed.indexOf('=');
    const colonIdx = trimmed.indexOf(':');

    if (eqIdx !== -1 && (colonIdx === -1 || eqIdx < colonIdx)) {
      key = trimmed.substring(0, eqIdx).trim();
      value = trimmed.substring(eqIdx + 1).trim();
    } else if (colonIdx !== -1) {
      key = trimmed.substring(0, colonIdx).trim();
      value = trimmed.substring(colonIdx + 1).trim();
    } else {
      key = trimmed;
      value = '';
    }

    if (key) {
      if (isReservedAttrKey(key)) {
        if (key.trim().toLowerCase() === 'build_type') {
          pastedBuildTypes = value
            .split(',')
            .map(s => s.trim())
            .filter(Boolean);
        }
      } else {
        attrs.push({ key, value });
      }
    }
  });

  return { attrs, pastedBuildTypes };
}

/** 将批量粘贴结果合并至现有自定义参数与构建类型（同名参数覆盖，新参数追加） */
export function mergeBatchPasteAttrs(
  existingAttrs: CustomAttrEntry[],
  existingBuildTypes: string[],
  pasteContent: string,
): MergedBatchPasteResult {
  const { attrs: parsedAttrs, pastedBuildTypes } = parseBatchPasteAttrs(pasteContent);
  const nextBuildTypes = pastedBuildTypes !== null ? pastedBuildTypes : existingBuildTypes;
  const updatedAttrs = [...existingAttrs];

  parsedAttrs.forEach(newAttr => {
    const idx = updatedAttrs.findIndex(item => item.key.trim() === newAttr.key);
    if (idx !== -1) {
      updatedAttrs[idx] = newAttr;
    } else {
      updatedAttrs.push(newAttr);
    }
  });

  return {
    customAttrs: updatedAttrs,
    buildTypes: nextBuildTypes,
    hasBuildTypesOverride: pastedBuildTypes !== null,
  };
}

/** 将自定义构建参数格式化为可复制到剪贴板的 KEY=VALUE 文本（非管理员自动脱敏敏感项） */
export function formatAttrsForCopy(customAttrs: CustomAttrEntry[], isAdmin: boolean): string {
  return customAttrs
    .filter(item => item.key.trim() !== '' || item.value.trim() !== '')
    .map(item => {
      const trimmedVal = item.value.trim();
      const val = !isAdmin && isSensitiveParamKey(item.key) ? (trimmedVal ? '******' : '') : trimmedVal;
      return `${item.key.trim()}=${val}`;
    })
    .join('\n');
}

/** 生成用于表单脏检查的规范化 JSON 快照 */
export function computeFormSnapshot(input: FormSnapshotInput): string {
  const {
    scheme,
    customAttrs,
    buildTypes,
    mrTrigger,
    dailyBuild,
    dailyBuildTime,
    manualBranchText,
    isManualBranchMode,
  } = input;

  if (!scheme) return '';

  const effectiveBranch = (isManualBranchMode ? manualBranchText : scheme.branchs || '').trim();
  const sortedAttrs = (customAttrs || [])
    .map(a => ({ key: (a.key || '').trim(), value: (a.value || '').trim() }))
    .filter(a => a.key || a.value)
    .sort((a, b) => a.key.localeCompare(b.key));
  const sortedTypes = [...(buildTypes || [])].sort();

  return JSON.stringify({
    name: (scheme.name || '').trim(),
    repository_id: Number(scheme.repository_id || 0),
    pipeline_id: Number(scheme.pipeline_id || 0),
    branchs: effectiveBranch,
    languages: (scheme.languages || '').trim(),
    mr_trigger: Boolean(mrTrigger),
    daily_build: Boolean(dailyBuild),
    daily_build_time: (dailyBuildTime || '').trim(),
    buildTypes: sortedTypes,
    customAttrs: sortedAttrs,
  });
}
