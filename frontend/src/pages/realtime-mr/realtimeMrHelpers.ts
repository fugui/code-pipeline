/**
 * 判断查询参数是否为旧版双 Tab 门禁拦截日志链接（?tab=gate-logs）
 */
export function isLegacyGateLogsQuery(params: URLSearchParams): boolean {
  return params.get('tab') === 'gate-logs';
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
