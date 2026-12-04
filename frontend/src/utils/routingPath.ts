import {
  resolveEffectiveEmbedded,
  resolveHostPath,
  resolveModulePath,
} from '@code/common/routing';

export const PIPELINE_BASE_PATH = '/pipeline';

/**
 * 解析 code-pipeline 模块内部路由路径：
 * - 嵌入 CodeBench 门户时自动幂等拼接 /pipeline 前缀（对 /pipeline-config 等不同段名正确拼接）；
 * - 独立模式下保持模块根相对路径（由 BrowserRouter basename="/pipeline" 统一承接）。
 */
export function resolvePipelinePath(path: string, isEmbedded?: boolean): string {
  return resolveModulePath(path, PIPELINE_BASE_PATH, isEmbedded);
}

/**
 * 解析 CodeBench 宿主级路由路径（如 /admin/teams/repositories），不附加 /pipeline 前缀。
 */
export function resolvePipelineHostPath(path: string): string {
  return resolveHostPath(path);
}

export { resolveEffectiveEmbedded };
