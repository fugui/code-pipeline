import { resolveRepoWebUrl } from '@code/common/src/utils/urlUtils.ts';

const UNSAFE_SCHEME_RE = /^(?:javascript|data|vbscript|file|blob|mailto):/i;

function sanitizeCandidate(value?: string | null): string {
  const trimmed = (value || '').trim();
  if (!trimmed || UNSAFE_SCHEME_RE.test(trimmed)) {
    return '';
  }
  return trimmed;
}

/**
 * 归一化为面向浏览器打开的代码仓 Web URL：
 * - 优先使用 HTTP/HTTPS，缺失时尝试将 SSH/SCP 地址转换为 HTTPS
 * - 显式拦截 javascript:/data:/vbscript:/file: 等非安全协议（防止 SCP 正则误判）
 * - 仅允许 http:// / https:// 协议，去除尾部 .git 与斜杠
 */
export function normalizeRepoWebUrl(
  httpUrl?: string | null,
  sshUrl?: string | null,
): string {
  const raw = resolveRepoWebUrl(sanitizeCandidate(httpUrl), sanitizeCandidate(sshUrl)).trim();
  if (!raw) return '';
  if (!raw.startsWith('http://') && !raw.startsWith('https://')) {
    return '';
  }
  return raw.replace(/\/+$/, '').replace(/\.git$/i, '').replace(/\/+$/, '');
}

/**
 * 基于代码仓地址推导其归属代码组（支持嵌套组与反向代理路径前缀）的浏览器访问地址。
 * 若路径段数不足 2 段，无法安全区分组路径，返回空字符串。
 */
export function deriveGroupWebUrl(
  httpUrl?: string | null,
  sshUrl?: string | null,
): string {
  const repoUrl = normalizeRepoWebUrl(httpUrl, sshUrl);
  if (!repoUrl) return '';
  try {
    const parsed = new URL(repoUrl);
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      return '';
    }
    const segments = parsed.pathname.split('/').filter(Boolean);
    if (segments.length < 2) {
      return '';
    }
    const parentSegments = segments.slice(0, -1);
    return `${parsed.origin}/${parentSegments.join('/')}`;
  } catch {
    return '';
  }
}

/**
 * 基于代码仓地址与分支名推导远端分支浏览 URL（GitLab/CodeHub 通用 `/-/tree/<branch>` 格式）。
 */
export function deriveBranchWebUrl(
  httpUrl?: string | null,
  branchName?: string | null,
  sshUrl?: string | null,
): string {
  const repoUrl = normalizeRepoWebUrl(httpUrl, sshUrl);
  const branch = (branchName || '').trim();
  if (!repoUrl || !branch) return '';
  const encodedBranch = branch
    .split('/')
    .map(seg => encodeURIComponent(seg))
    .join('/');
  return `${repoUrl}/-/tree/${encodedBranch}`;
}
