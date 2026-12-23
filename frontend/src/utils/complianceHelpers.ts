import type {
  ComplianceAuditJob,
  ComplianceCheckResult,
  ComplianceCheckStatus,
  ComplianceRemediationLog,
  RemediationItemResult,
  RemediationPlanItem,
  RepoComplianceReport,
} from '../types.ts';
import { normalizeRepoWebUrl } from './repoLinks.ts';

export const COMPLIANCE_DIMENSION_ORDER = [
  'global_config',
  'mr_review_security',
  'quality_gate',
  'traceability',
  'branch_protection',
  'branch_hygiene',
  'ownership',
  'engineering',
] as const;

export const COMPLIANCE_DIMENSION_LABELS: Record<string, string> = {
  global_config: '全局配置与安全边界',
  mr_review_security: 'MR 评审防线与防绕过',
  quality_gate: '质量红线与 CI 门禁',
  traceability: '过程追溯与单据闭环',
  branch_protection: '分支保护配置',
  branch_hygiene: '分支卫生健康',
  ownership: '架构归属治理',
  engineering: '自动化工程接入',
};

export interface ComplianceSummaryCounts {
  total: number;
  passed: number;
  failed: number;
  unknown: number;
  exempted: number;
  hasCriticalFailure: boolean;
}

export interface ComplianceDimensionGroup {
  dimension: string;
  label: string;
  items: ComplianceCheckResult[];
}

export interface AuditJobProgress {
  percent: number;
  isTerminal: boolean;
}

export type ComplianceGradeFilter = '' | 'A' | 'B' | 'C' | 'D' | 'unaudited';

/**
 * 归一化单条合规检查结果的状态，向后兼容仅含 passed 布尔值的历史快照。
 */
export function normalizeCheckStatus(
  item: Pick<ComplianceCheckResult, 'passed' | 'status'>,
): ComplianceCheckStatus {
  if (
    item.status === 'passed' ||
    item.status === 'failed' ||
    item.status === 'unknown' ||
    item.status === 'exempted'
  ) {
    return item.status;
  }
  return item.passed ? 'passed' : 'failed';
}

/**
 * 汇总合规报告的四态计数与是否存在 critical 红线未过。
 */
export function summarizeComplianceReport(
  report: RepoComplianceReport | null | undefined,
): ComplianceSummaryCounts {
  if (!report) {
    return {
      total: 0,
      passed: 0,
      failed: 0,
      unknown: 0,
      exempted: 0,
      hasCriticalFailure: false,
    };
  }

  const details = Array.isArray(report.details) ? report.details : [];
  if (details.length === 0) {
    return {
      total: report.total_checks || 0,
      passed: report.passed_checks || 0,
      failed: report.failed_checks || 0,
      unknown: report.unknown_checks || 0,
      exempted: report.exempted_checks || 0,
      hasCriticalFailure: false,
    };
  }

  let passed = 0;
  let failed = 0;
  let unknown = 0;
  let exempted = 0;
  let hasCriticalFailure = false;

  for (const item of details) {
    const st = normalizeCheckStatus(item);
    switch (st) {
      case 'passed':
        passed += 1;
        break;
      case 'exempted':
        exempted += 1;
        break;
      case 'unknown':
        unknown += 1;
        break;
      default:
        failed += 1;
        if (item.severity === 'critical') {
          hasCriticalFailure = true;
        }
        break;
    }
  }

  return {
    total: details.length,
    passed,
    failed,
    unknown,
    exempted,
    hasCriticalFailure,
  };
}

/**
 * 按 8 大标准维度顺序分组检查明细，并过滤空维度。
 */
export function groupChecksByDimension(
  details: ComplianceCheckResult[] | null | undefined,
): ComplianceDimensionGroup[] {
  if (!Array.isArray(details) || details.length === 0) {
    return [];
  }

  const map = new Map<string, ComplianceCheckResult[]>();
  for (const item of details) {
    const dim = item.dimension || 'other';
    const list = map.get(dim);
    if (list) {
      list.push(item);
    } else {
      map.set(dim, [item]);
    }
  }

  const groups: ComplianceDimensionGroup[] = [];
  const visited = new Set<string>();

  for (const dim of COMPLIANCE_DIMENSION_ORDER) {
    const items = map.get(dim);
    if (items && items.length > 0) {
      groups.push({
        dimension: dim,
        label: COMPLIANCE_DIMENSION_LABELS[dim] || dim,
        items,
      });
      visited.add(dim);
    }
  }

  for (const [dim, items] of map.entries()) {
    if (!visited.has(dim) && items.length > 0) {
      groups.push({
        dimension: dim,
        label: COMPLIANCE_DIMENSION_LABELS[dim] || dim,
        items,
      });
    }
  }

  return groups;
}

/**
 * 判断仓库合规报告是否匹配大盘合规等级与缺失规则筛选条件。
 */
export function matchesComplianceFilter(
  report: RepoComplianceReport | undefined,
  gradeFilter: string,
  failedKeyFilter: string,
): boolean {
  if (gradeFilter) {
    if (gradeFilter === 'unaudited') {
      if (report) return false;
    } else if (!report || report.grade !== gradeFilter) {
      return false;
    }
  }

  if (failedKeyFilter) {
    if (!report || !Array.isArray(report.details)) {
      return false;
    }
    const hit = report.details.some(
      (item) => item.check_key === failedKeyFilter && normalizeCheckStatus(item) === 'failed',
    );
    if (!hit) return false;
  }

  return true;
}

/**
 * 计算异步巡检任务的进度百分比与终态标记。
 */
export function computeAuditJobProgress(job: ComplianceAuditJob | null | undefined): AuditJobProgress {
  if (!job) {
    return { percent: 0, isTerminal: false };
  }
  const isTerminal =
    job.status === 'completed' || job.status === 'failed' || job.status === 'cancelled';

  if (job.total_repos > 0) {
    const raw = Math.round((job.completed_repos / job.total_repos) * 100);
    return {
      percent: Math.max(0, Math.min(100, raw)),
      isTerminal,
    };
  }
  return {
    percent: job.status === 'completed' ? 100 : 0,
    isTerminal,
  };
}

/**
 * 返回合规等级对应的语义修饰符。
 */
export function getComplianceGradeTone(grade?: string): 'a' | 'b' | 'c' | 'd' | 'unknown' {
  switch (grade) {
    case 'A':
      return 'a';
    case 'B':
      return 'b';
    case 'C':
      return 'c';
    case 'D':
      return 'd';
    default:
      return 'unknown';
  }
}

export interface GroupedRemediationPlanItems {
  safeAuto: RemediationPlanItem[];
  blockingAuto: RemediationPlanItem[];
  guidedOrManual: RemediationPlanItem[];
}

/**
 * 将一键合格预览条目分为「低风险自动项」「阻断类强门禁」「人工/引导项」三组。
 */
export function groupRemediationPlanItems(
  items: RemediationPlanItem[] | null | undefined,
): GroupedRemediationPlanItems {
  const safeAuto: RemediationPlanItem[] = [];
  const blockingAuto: RemediationPlanItem[] = [];
  const guidedOrManual: RemediationPlanItem[] = [];
  if (!Array.isArray(items)) {
    return { safeAuto, blockingAuto, guidedOrManual };
  }
  for (const item of items) {
    if (item.remediation_type !== 'auto') {
      guidedOrManual.push(item);
    } else if (item.risk_level === 'blocking') {
      blockingAuto.push(item);
    } else {
      safeAuto.push(item);
    }
  }
  return { safeAuto, blockingAuto, guidedOrManual };
}

/**
 * 依据 D-1 规则计算默认勾选的 check_key 列表（仅 auto + safe/default_selected + preflight 通过）。
 */
export function getDefaultSelectedRemediationKeys(
  items: RemediationPlanItem[] | null | undefined,
): string[] {
  if (!Array.isArray(items)) {
    return [];
  }
  return items
    .filter((it) => it.remediation_type === 'auto' && it.default_selected && it.preflight_passed)
    .map((it) => it.check_key);
}

/**
 * 判断已勾选的 check_key 中是否包含任意阻断类强门禁。
 */
export function hasSelectedBlockingKey(
  items: RemediationPlanItem[] | null | undefined,
  selectedKeys: string[],
): boolean {
  if (!Array.isArray(items) || selectedKeys.length === 0) {
    return false;
  }
  const selectedSet = new Set(selectedKeys);
  return items.some((it) => selectedSet.has(it.check_key) && it.risk_level === 'blocking');
}

/**
 * 识别逐项修复结果中是否存在 CodeHub 403 CH.00401008 无写权限错误。
 */
export function hasPermissionDeniedResult(
  results: RemediationItemResult[] | null | undefined,
): boolean {
  if (!Array.isArray(results)) {
    return false;
  }
  return results.some(
    (r) =>
      r.error_code === 'CH.00401008' ||
      (typeof r.error_reason === 'string' && r.error_reason.includes('CH.00401008')),
  );
}

/**
 * 判断修复流水记录是否允许执行基于快照回滚。
 */
export function canRollbackRemediationLog(
  log: ComplianceRemediationLog | null | undefined,
): boolean {
  if (!log) {
    return false;
  }
  if (log.action_type === 'rollback' || log.status === 'running') {
    return false;
  }
  return Array.isArray(log.selected_keys) && log.selected_keys.length > 0;
}

/**
 * 解析基线模板绑定的代码组 ID 列表，兼容后端 JSON 数组与字符串形式。
 */
export function parseBaselineGroupIds(
  raw: number[] | string | null | undefined,
): number[] {
  if (!raw) {
    return [];
  }
  let parsed: unknown = raw;
  if (typeof raw === 'string') {
    const trimmed = raw.trim();
    if (!trimmed) {
      return [];
    }
    try {
      parsed = JSON.parse(trimmed);
    } catch {
      return [];
    }
  }
  if (!Array.isArray(parsed)) {
    return [];
  }
  const seen = new Set<number>();
  const result: number[] = [];
  for (const item of parsed) {
    const num = typeof item === 'number' ? item : Number(item);
    if (Number.isInteger(num) && num > 0 && !seen.has(num)) {
      seen.add(num);
      result.push(num);
    }
  }
  return result;
}

export interface ManagedRepoPathCandidate {
  name?: string;
  http_url?: string;
  ssh_url?: string;
  group?: { full_path?: string };
}

function trimSlashes(value?: string | null): string {
  return (value || '').trim().replace(/^\/+|\/+$/g, '');
}

/**
 * 解析被管代码仓用于 CodeHub OAuth 仓库级授权的规范路径（如 org/team/repo）。
 * 优先级：后端计划返回的 repo_path > HTTP/SSH URL 路径 > group.full_path/name。
 */
export function resolveManagedRepoResourcePath(
  repo: ManagedRepoPathCandidate | null | undefined,
  planRepoPath?: string | null,
): string {
  const fromPlan = trimSlashes(planRepoPath);
  if (fromPlan) {
    return fromPlan;
  }
  const webUrl = normalizeRepoWebUrl(repo?.http_url, repo?.ssh_url);
  if (webUrl) {
    try {
      const fromUrl = trimSlashes(new URL(webUrl).pathname);
      if (fromUrl) {
        return fromUrl;
      }
    } catch {
      // URL 解析失败时继续回落组路径与仓库名拼接
    }
  }
  return [trimSlashes(repo?.group?.full_path), trimSlashes(repo?.name)]
    .filter(Boolean)
    .join('/');
}

/**
 * 判断用户当前 OAuth 授权范围是否覆盖目标代码仓。
 * hasGlobalGrant=true 或 granted_resources 为空代表无仓库级限制的通用授权，视为覆盖全部仓库。
 */
export function isRepoCoveredByOAuthGrant(
  grantedResources: string[] | null | undefined,
  repoPath: string,
  hasGlobalGrant?: boolean,
): boolean {
  if (hasGlobalGrant === true) {
    return true;
  }
  if (!Array.isArray(grantedResources) || grantedResources.length === 0) {
    return true;
  }
  const target = trimSlashes(repoPath);
  if (!target) {
    return false;
  }
  return grantedResources.some((item) => trimSlashes(item) === target);
}

/**
 * 构造 CodeHub OAuth 授权回调后的站内回跳路径，清理旧结果参数并保留当前代码仓抽屉上下文。
 */
export function buildOAuthReturnToPath(
  pathname: string,
  search: string,
  repoId?: number | null,
  tab: string = 'compliance',
): string {
  const params = new URLSearchParams(search);
  params.delete('codehub_oauth');
  if (repoId && Number.isInteger(repoId) && repoId > 0) {
    params.set('repo_id', String(repoId));
    params.set('tab', tab || 'compliance');
  }
  const qs = params.toString();
  return `${pathname}${qs ? `?${qs}` : ''}`;
}
