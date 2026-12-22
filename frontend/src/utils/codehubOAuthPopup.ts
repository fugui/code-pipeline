export const CODEHUB_OAUTH_CHANNEL = 'codehub_oauth';
export const CODEHUB_OAUTH_MESSAGE_TYPE = 'codehub_oauth_result';
export const CODEHUB_OAUTH_POPUP_NAME = 'codehub_oauth_authorize';

export interface CodeHubOAuthPopupMessage {
  type: typeof CODEHUB_OAUTH_MESSAGE_TYPE;
  status: 'success' | 'error';
  granted_resources?: string[];
}

export interface WindowGeometry {
  screenX?: number;
  screenY?: number;
  outerWidth?: number;
  outerHeight?: number;
}

/**
 * 严格校验并归一化 OAuth 授权弹窗回传的消息载荷。
 */
export function parseCodeHubOAuthPopupMessage(raw: unknown): CodeHubOAuthPopupMessage | null {
  if (!raw || typeof raw !== 'object') {
    return null;
  }
  const obj = raw as Record<string, unknown>;
  if (obj.type !== CODEHUB_OAUTH_MESSAGE_TYPE) {
    return null;
  }
  if (obj.status !== 'success' && obj.status !== 'error') {
    return null;
  }
  const result: CodeHubOAuthPopupMessage = {
    type: CODEHUB_OAUTH_MESSAGE_TYPE,
    status: obj.status,
  };
  if (Array.isArray(obj.granted_resources)) {
    const cleaned = obj.granted_resources
      .filter((item): item is string => typeof item === 'string')
      .map((item) => item.trim())
      .filter(Boolean);
    if (cleaned.length > 0) {
      result.granted_resources = cleaned;
    }
  }
  return result;
}

/**
 * 计算居中的 OAuth 授权弹窗窗口特性串（不附加 noopener/noreferrer 以保留 window.opener）。
 */
export function buildOAuthPopupFeatures(win?: WindowGeometry): string {
  const width = 640;
  const height = 740;
  const screenX = typeof win?.screenX === 'number' && Number.isFinite(win.screenX) ? win.screenX : 0;
  const screenY = typeof win?.screenY === 'number' && Number.isFinite(win.screenY) ? win.screenY : 0;
  const outerWidth =
    typeof win?.outerWidth === 'number' && Number.isFinite(win.outerWidth) && win.outerWidth > 0
      ? win.outerWidth
      : 1280;
  const outerHeight =
    typeof win?.outerHeight === 'number' && Number.isFinite(win.outerHeight) && win.outerHeight > 0
      ? win.outerHeight
      : 800;
  const left = Math.max(0, Math.round(screenX + (outerWidth - width) / 2));
  const top = Math.max(0, Math.round(screenY + (outerHeight - height) / 2));
  return `width=${width},height=${height},left=${left},top=${top},resizable=yes,scrollbars=yes`;
}
