import type { QuadrantCode } from '../types.ts';

export type GovernanceBadgeTone = 'success' | 'warning' | 'danger' | 'info' | 'neutral';

export interface QuadrantMeta {
  code: QuadrantCode;
  label: string;
  tone: GovernanceBadgeTone;
  description: string;
}

export const QUADRANT_META: Record<QuadrantCode, QuadrantMeta> = {
  retain: {
    code: 'retain',
    label: '保留纳管',
    tone: 'success',
    description: '活跃且核心指标完备，建议保留并持续看护',
  },
  bind_required: {
    code: 'bind_required',
    label: '补绑架构',
    tone: 'warning',
    description: '存在活跃研发或 CI，但尚未完成架构模块绑定',
  },
  archive_candidate: {
    code: 'archive_candidate',
    label: '归档候选',
    tone: 'danger',
    description: '长期静默且无活跃 CI/架构绑定，建议发起归档审批',
  },
  exempt: {
    code: 'exempt',
    label: '豁免打标',
    tone: 'info',
    description: '命中公共/工具/验证仓豁免标签，免除架构绑定强约束',
  },
  pending_refresh: {
    code: 'pending_refresh',
    label: '待复采',
    tone: 'neutral',
    description: '尚无分支采集数据或时间戳缺失，建议触发一次巡检复采',
  },
};

export const STANDARD_EXEMPT_TAGS = [
  'tool',
  'verify',
  'validation',
  'demo',
  'sandbox',
  'common',
  'infra',
  '工具仓',
  '验证仓',
  '构建',
  '公共',
  '接口',
  '文档',
] as const;

/**
 * 解析逗号分隔（兼容中英文逗号）的标签字符串并去除空白。
 */
export function parseTagList(raw: string): string[] {
  if (!raw || !raw.trim()) return [];
  return raw
    .split(/[,，]/)
    .map((t) => t.trim())
    .filter(Boolean);
}

/**
 * 大小写不敏感切换单个标签，并返回规范化的英文逗号分隔字符串。
 */
export function toggleTagInString(raw: string, tag: string): string {
  const target = tag.trim();
  if (!target) return parseTagList(raw).join(', ');
  const list = parseTagList(raw);
  const exists = list.some((t) => t.toLowerCase() === target.toLowerCase());
  const next = exists
    ? list.filter((t) => t.toLowerCase() !== target.toLowerCase())
    : [...list, target];
  return next.join(', ');
}

/**
 * 查找标签字符串中命中的首个标准豁免标签（大小写不敏感），未命中返回 null。
 */
export function findMatchedExemptTag(
  raw: string,
  exemptTags: readonly string[] = STANDARD_EXEMPT_TAGS,
): string | null {
  const list = parseTagList(raw);
  if (list.length === 0 || exemptTags.length === 0) return null;
  const allowedSet = new Set(exemptTags.map((t) => t.trim().toLowerCase()).filter(Boolean));
  for (const tag of list) {
    if (allowedSet.has(tag.toLowerCase())) {
      return tag;
    }
  }
  return null;
}

/**
 * 判断标签字符串是否包含至少一个标准豁免标签（大小写不敏感）。
 */
export function hasExemptTag(
  raw: string,
  exemptTags: readonly string[] = STANDARD_EXEMPT_TAGS,
): boolean {
  return findMatchedExemptTag(raw, exemptTags) !== null;
}

export function getQuadrantMeta(quadrant: string | undefined | null): QuadrantMeta {
  if (quadrant && quadrant in QUADRANT_META) {
    return QUADRANT_META[quadrant as QuadrantCode];
  }
  return {
    code: 'pending_refresh',
    label: quadrant || '未知象限',
    tone: 'neutral',
    description: '待评估状态',
  };
}

export interface FormattedDelta {
  text: string;
  tone: 'positive' | 'negative' | 'neutral';
}

/**
 * 格式化百分比周环比变化；当 invertGood=true（如僵尸分支占比）时，下降为正向（positive）。
 */
export function formatDeltaPercent(
  delta: number | null | undefined,
  invertGood = false,
): FormattedDelta {
  if (delta === null || delta === undefined || Number.isNaN(delta)) {
    return { text: '--', tone: 'neutral' };
  }
  const rounded = Math.round(delta * 100) / 100;
  if (rounded === 0) {
    return { text: '0.00%', tone: 'neutral' };
  }
  const sign = rounded > 0 ? '+' : '';
  const text = `${sign}${rounded.toFixed(2)}%`;
  const isPositive = invertGood ? rounded < 0 : rounded > 0;
  return {
    text,
    tone: isPositive ? 'positive' : 'negative',
  };
}

/**
 * 格式化分数类周环比变化（如合规均分）。
 */
export function formatDeltaScore(delta: number | null | undefined): FormattedDelta {
  if (delta === null || delta === undefined || Number.isNaN(delta)) {
    return { text: '--', tone: 'neutral' };
  }
  const rounded = Math.round(delta * 100) / 100;
  if (rounded === 0) {
    return { text: '0.0', tone: 'neutral' };
  }
  const sign = rounded > 0 ? '+' : '';
  return {
    text: `${sign}${rounded.toFixed(2)}`,
    tone: rounded > 0 ? 'positive' : 'negative',
  };
}

/**
 * 将数值序列缩放为原生 SVG polyline 的 points 字符串，兼容空数组、单点与全等极值。
 */
export function buildTrendPolylinePoints(
  values: number[],
  width: number,
  height: number,
  padding = 12,
  fixedRange?: [number, number],
): string {
  if (!Array.isArray(values) || values.length === 0 || width <= padding * 2 || height <= padding * 2) {
    return '';
  }

  const innerW = width - padding * 2;
  const innerH = height - padding * 2;

  let minVal = fixedRange ? fixedRange[0] : Math.min(...values);
  let maxVal = fixedRange ? fixedRange[1] : Math.max(...values);
  if (maxVal <= minVal) {
    minVal -= 1;
    maxVal += 1;
  }

  if (values.length === 1) {
    const ratio = (values[0] - minVal) / (maxVal - minVal);
    const y = padding + innerH * (1 - Math.min(1, Math.max(0, ratio)));
    const x = padding + innerW / 2;
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  }

  return values
    .map((val, idx) => {
      const x = padding + (innerW * idx) / (values.length - 1);
      const ratio = (val - minVal) / (maxVal - minVal);
      const clamped = Math.min(1, Math.max(0, ratio));
      const y = padding + innerH * (1 - clamped);
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(' ');
}

/**
 * 计算豁免记录距离到期日剩余整天数（向上取整，已过期返回 <= 0）。
 */
export function computeExemptionDaysLeft(
  expiresAt: string | null | undefined,
  now: Date = new Date(),
): number | null {
  if (!expiresAt) return null;
  const ts = Date.parse(expiresAt);
  if (Number.isNaN(ts)) return null;
  const diffMs = ts - now.getTime();
  return Math.ceil(diffMs / (24 * 60 * 60 * 1000));
}

/**
 * 判断生效中的豁免是否在 thresholdDays（默认 7 天）内即将到期。
 */
export function isExemptionExpiringSoon(
  expiresAt: string | null | undefined,
  status = 'approved',
  thresholdDays = 7,
  now: Date = new Date(),
): boolean {
  if (status !== 'approved') return false;
  const daysLeft = computeExemptionDaysLeft(expiresAt, now);
  if (daysLeft === null) return false;
  return daysLeft >= 0 && daysLeft <= thresholdDays;
}

export function formatShortDate(raw: string | null | undefined): string {
  if (!raw) return '--';
  const d = new Date(raw);
  if (Number.isNaN(d.getTime())) return raw;
  return d.toLocaleDateString('zh-CN');
}

export function formatDateTime(raw: string | null | undefined): string {
  if (!raw) return '--';
  const d = new Date(raw);
  if (Number.isNaN(d.getTime())) return raw;
  return d.toLocaleString('zh-CN', { hour12: false });
}
