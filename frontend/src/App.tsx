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
import { configureApiClient, getCurrentUser } from './api';
import { PipelineSchemeProvider, usePipelineScheme } from './contexts/PipelineSchemeContext';
import { AppSidebar } from './components/AppSidebar';
import { PipelineRoutes, type RouteContextProps } from './routes/PipelineRoutes';

setupFetchInterceptor({ appPrefix: '/pipeline' });

interface AppProps {
  isEmbedded?: boolean;
}

const PipelineAppShell: React.FC<RouteContextProps & { user: User; onLogout: () => void }> = ({
  user,
  onLogout,
  ...routeProps
}) => {
  const { setActiveExec } = usePipelineScheme();
  return (
    <div className="pipeline-app">
      <div style={{ display: 'flex', minHeight: '100vh' }}>
        {!routeProps.isEmbedded && (
          <AppSidebar user={user} onNavigate={() => setActiveExec(null)} onLogout={onLogout} />
        )}
        <main style={{ flex: 1, padding: '32px 40px', overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 24 }}>
          <PipelineRoutes {...routeProps} allowPrefixFallback />
        </main>
      </div>
    </div>
  );
};

const PipelineAppContent: React.FC<AppProps> = ({ isEmbedded = false }) => {
  const apiBase = isEmbedded ? '/pipeline/api' : '/api';
  const [token, setToken] = useState<string | null>(
    () => localStorage.getItem('code_shield_token') || localStorage.getItem(AUTH_TOKEN_KEY),
  );
  const [user, setUser] = useState<User | null>(null);
  const [meLoading, setMeLoading] = useState(true);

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

  if (meLoading) {
    return (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 16, justifyContent: 'center', alignItems: 'center', height: '100vh' }}>
        <Loader2 className="animate-spin" size={48} color="#6366f1" />
        <p style={{ color: 'var(--text-secondary)' }}>正在校验用户身份，请稍后...</p>
      </div>
    );
  }

  if (!token || !user) {
    if (isEmbedded) {
      if (window.top && window.top !== window) window.top.location.href = '/';
      else window.location.href = '/';
      return (
        <div className="pipeline-app" style={{ display: 'flex', flexDirection: 'column', gap: 16, justifyContent: 'center', alignItems: 'center', height: '100vh' }}>
          <Loader2 className="animate-spin" size={48} color="#6366f1" />
          <p style={{ color: 'var(--text-secondary)' }}>登录凭证已失效，正在重定向至统一登录页面...</p>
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
        isEmbedded={isEmbedded}
        isAdmin={isAdmin}
        isSuperAdmin={isSuperAdmin}
        canManageArch={canManageArch}
        apiBase={apiBase}
        token={token}
        user={user}
        onLogout={handleLogout}
      />
    </PipelineSchemeProvider>
  );
};

const App: React.FC<AppProps> = (props) => (
  <ToastProvider>
    <ConfirmProvider>
      <PipelineAppContent {...props} />
    </ConfirmProvider>
  </ToastProvider>
);

export default App;
