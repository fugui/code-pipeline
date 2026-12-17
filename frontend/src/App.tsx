import './index.css';
import React, { useEffect, useState, useCallback } from 'react';
import { Loader2 } from 'lucide-react';
import {
  AUTH_TOKEN_KEY,
  ConfirmProvider,
  ToastProvider,
  UnifiedLogin,
  setupFetchInterceptor,
} from '@code/common';

import type { User } from './types';
import {
  configureApiClient,
  getApprovalCapabilities,
  getCurrentUser,
  getUnreadNotificationCount,
} from './api';
import { PipelineSchemeProvider, usePipelineScheme } from './contexts/PipelineSchemeContext';
import { AppSidebar } from './components/AppSidebar';
import { PipelineRoutes, type RouteContextProps } from './routes/PipelineRoutes';
import {
  PIPELINE_BASE_PATH,
  PipelineRoutingProvider,
  resolveEffectiveEmbedded,
} from './utils/routing';

setupFetchInterceptor({ appPrefix: PIPELINE_BASE_PATH });

interface AppProps {
  isEmbedded?: boolean;
}

const PipelineAppShell: React.FC<
  RouteContextProps & {
    user: User;
    pendingReviewCount: number;
    unreadNotificationCount: number;
    onLogout: () => void;
  }
> = ({
  user,
  pendingReviewCount,
  unreadNotificationCount,
  onLogout,
  ...routeProps
}) => {
  const { setActiveExec } = usePipelineScheme();
  return (
    <div className={`pipeline-app${routeProps.isEmbedded ? ' pipeline-app--embedded' : ''}`}>
      <div className="code-pipeline-shell">
        {!routeProps.isEmbedded && (
          <AppSidebar
            user={user}
            pendingReviewCount={pendingReviewCount}
            unreadNotificationCount={unreadNotificationCount}
            onNavigate={() => setActiveExec(null)}
            onLogout={onLogout}
          />
        )}
        <main className="code-pipeline-main">
          <PipelineRoutes {...routeProps} allowPrefixFallback />
        </main>
      </div>
    </div>
  );
};

const PipelineAppContent: React.FC<AppProps> = ({ isEmbedded = false }) => {
  const effectiveEmbedded = resolveEffectiveEmbedded(isEmbedded);
  const apiBase = effectiveEmbedded ? `${PIPELINE_BASE_PATH}/api` : '/api';
  const [token, setToken] = useState<string | null>(
    () => localStorage.getItem('code_shield_token') || localStorage.getItem(AUTH_TOKEN_KEY),
  );
  const [user, setUser] = useState<User | null>(null);
  const [meLoading, setMeLoading] = useState(true);
  const [pendingReviewCount, setPendingReviewCount] = useState(0);
  const [unreadNotificationCount, setUnreadNotificationCount] = useState(0);

  const handleLogout = useCallback(() => {
    localStorage.removeItem(AUTH_TOKEN_KEY);
    setToken(null);
    setUser(null);
  }, []);

  useEffect(() => {
    configureApiClient({ apiBase, getToken: () => token });
  }, [apiBase, token]);

  useEffect(() => {
    if (!token) {
      setMeLoading(false);
      return;
    }
    setMeLoading(true);
    getCurrentUser({ apiBase, token })
      .then(data => setUser(data))
      .catch(() => handleLogout())
      .finally(() => setMeLoading(false));
  }, [token, apiBase, handleLogout]);

  useEffect(() => {
    if (!token || !user || effectiveEmbedded) {
      setPendingReviewCount(0);
      setUnreadNotificationCount(0);
      return;
    }
    const loadCaps = () => {
      getApprovalCapabilities({ apiBase, token })
        .then(caps => setPendingReviewCount(caps.pending_review_count || 0))
        .catch(() => setPendingReviewCount(0));
    };
    const loadUnread = () => {
      getUnreadNotificationCount({ apiBase, token })
        .then(res => setUnreadNotificationCount(res.unread_count || 0))
        .catch(() => setUnreadNotificationCount(0));
    };
    loadCaps();
    loadUnread();
    window.addEventListener('pipeline:approval-updated', loadCaps);
    window.addEventListener('pipeline:notification-updated', loadUnread);
    const timer = setInterval(loadUnread, 60000);
    return () => {
      window.removeEventListener('pipeline:approval-updated', loadCaps);
      window.removeEventListener('pipeline:notification-updated', loadUnread);
      clearInterval(timer);
    };
  }, [token, user, effectiveEmbedded, apiBase]);

  if (meLoading) {
    return (
      <div className={`code-pipeline-fullscreen-loader${effectiveEmbedded ? ' code-pipeline-fullscreen-loader--embedded' : ''}`}>
        <Loader2 className="animate-spin code-pipeline-loader-icon" size={48} />
        <p className="code-pipeline-loader-text">正在校验用户身份，请稍后...</p>
      </div>
    );
  }

  if (!token || !user) {
    if (effectiveEmbedded) {
      if (window.top && window.top !== window) window.top.location.href = '/';
      else window.location.href = '/';
      return (
        <div className="pipeline-app pipeline-app--embedded code-pipeline-fullscreen-loader code-pipeline-fullscreen-loader--embedded">
          <Loader2 className="animate-spin code-pipeline-loader-icon" size={48} />
          <p className="code-pipeline-loader-text">登录凭证已失效，正在重定向至统一登录页面...</p>
        </div>
      );
    }

    return (
      <UnifiedLogin
        systemName="Code-Pipeline 流水线系统"
        systemSubtitle="自动化构建、静态检查与质量红线门禁"
        systemDesc="提供高可靠流水线编排、多语言静态代码扫描、MR 实时门禁与多代码仓合规基线管控"
        onLoginSuccess={() => {
          setToken(localStorage.getItem(AUTH_TOKEN_KEY));
          window.location.reload();
        }}
      />
    );
  }

  const roles = Array.isArray(user.roles) ? user.roles : [];
  const isAdmin = roles.includes('super_admin') || roles.includes('pipeline_admin');
  const isSuperAdmin = roles.includes('super_admin');
  const canManageArch = roles.includes('super_admin') || roles.includes('bench_admin');

  return (
    <PipelineSchemeProvider apiBase={apiBase} token={token} isAdmin={isAdmin}>
      <PipelineAppShell
        isEmbedded={effectiveEmbedded}
        isAdmin={isAdmin}
        isSuperAdmin={isSuperAdmin}
        canManageArch={canManageArch}
        apiBase={apiBase}
        token={token}
        user={user}
        pendingReviewCount={pendingReviewCount}
        unreadNotificationCount={unreadNotificationCount}
        onLogout={handleLogout}
      />
    </PipelineSchemeProvider>
  );
};

const App: React.FC<AppProps> = (props) => (
  <PipelineRoutingProvider isEmbedded={props.isEmbedded}>
    <ToastProvider>
      <ConfirmProvider>
        <PipelineAppContent {...props} />
      </ConfirmProvider>
    </ToastProvider>
  </PipelineRoutingProvider>
);

export default App;
