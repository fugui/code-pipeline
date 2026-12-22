export type RealtimeMrTab = 'events' | 'gate-logs';

const TAB_SPECIFIC_KEYS = ['page', 'repo', 'author', 'username', 'passed', 'project_id'] as const;

/**
 * 解析 URL query 中的 tab 参数，仅允许 'gate-logs'，其余回退至 'events'
 */
export function resolveRealtimeMrTab(tabParam: string | null): RealtimeMrTab {
  return tabParam === 'gate-logs' ? 'gate-logs' : 'events';
}

/**
 * 构建切换 Tab 后的 URLSearchParams：
 * - 仅保留 pageSize（如有）
 * - 显式清除 page 与两个 Tab 各自专属的筛选参数
 * - nextTab 为 'gate-logs' 时设置 tab=gate-logs，为 'events' 时删除 tab
 */
export function buildRealtimeMrTabSearchParams(
  prev: URLSearchParams,
  nextTab: RealtimeMrTab,
): URLSearchParams {
  const next = new URLSearchParams();
  const pageSize = prev.get('pageSize');
  if (pageSize) {
    next.set('pageSize', pageSize);
  }
  for (const [key, value] of prev.entries()) {
    if (key === 'tab' || key === 'pageSize') continue;
    if ((TAB_SPECIFIC_KEYS as readonly string[]).includes(key)) continue;
    next.set(key, value);
  }
  if (nextTab === 'gate-logs') {
    next.set('tab', 'gate-logs');
  }
  return next;
}

/**
 * 计算表格行序号，兼容分页与每页条数变化
 */
export function computeRowSequence(page: number, pageSize: number, index: number): number {
  const safePage = Math.max(1, Number.isFinite(page) ? Math.floor(page) : 1);
  const safePageSize = Math.max(1, Number.isFinite(pageSize) ? Math.floor(pageSize) : 1);
  const safeIndex = Math.max(0, Number.isFinite(index) ? Math.floor(index) : 0);
  return (safePage - 1) * safePageSize + safeIndex + 1;
}

/**
 * 安全解析接口变更文件列表 JSON，过滤非字符串项
 */
export function parseInterfaceFiles(raw?: string): string[] {
  if (!raw) return [];
  try {
    const parsed: unknown = JSON.parse(raw);
    if (Array.isArray(parsed)) {
      return parsed.filter((item): item is string => typeof item === 'string');
    }
  } catch {
    // 忽略非法 JSON
  }
  return [];
}
