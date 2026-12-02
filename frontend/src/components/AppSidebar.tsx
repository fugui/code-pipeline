import React from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import {
  Activity,
  LayoutDashboard,
  GitBranch,
  LogOut,
  Eye,
  Shield,
  FileText,
  Server,
} from 'lucide-react';
import type { User } from '../types';

interface AppSidebarProps {
  user: User;
  onNavigate?: () => void;
  onLogout: () => void;
}

export const AppSidebar: React.FC<AppSidebarProps> = ({ user, onNavigate, onLogout }) => {
  const navigate = useNavigate();
  const location = useLocation();
  const path = location.pathname;

  const isActive = (target: string) => {
    if (target === '/dashboard') {
      return path === '/' || path === '/dashboard' || path.endsWith('/dashboard') && !path.includes('/managed-repos/dashboard');
    }
    if (target === '/managed-repos/hub') {
      return (
        path.endsWith('/managed-repos') ||
        path.endsWith('/managed-repos/hub')
      );
    }
    return path.endsWith(target);
  };

  const goTo = (target: string) => {
    onNavigate?.();
    navigate(target);
  };

  return (
    <aside
      className="glass-card"
      style={{
        width: 260,
        borderRadius: 0,
        borderTop: 'none',
        borderBottom: 'none',
        borderLeft: 'none',
        padding: 24,
        display: 'flex',
        flexDirection: 'column',
        justifyContent: 'space-between',
      }}
    >
      <div style={{ display: 'flex', flexDirection: 'column', gap: 32 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          <Activity color="#6366f1" size={24} />
          <span style={{ fontSize: 18, fontWeight: 700, letterSpacing: '0.5px' }}>Code-Pipeline</span>
        </div>

        <nav style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          <div style={{ padding: '0.4rem 0.6rem 0.2rem', fontSize: '0.7rem', fontWeight: 600, color: 'var(--text-secondary)', textTransform: 'uppercase', letterSpacing: '0.5px' }}>
            构建与检查
          </div>
          <button
            type="button"
            onClick={() => goTo('/dashboard')}
            className={`btn ${isActive('/dashboard') ? 'btn-primary' : 'btn-secondary'}`}
            style={{ justifyContent: 'flex-start', width: '100%' }}
          >
            <LayoutDashboard size={16} /> 仪表盘大屏
          </button>
          <button
            type="button"
            onClick={() => goTo('/repos')}
            className={`btn ${isActive('/repos') ? 'btn-primary' : 'btn-secondary'}`}
            style={{ justifyContent: 'flex-start', width: '100%' }}
          >
            <GitBranch size={16} /> 流水线配置
          </button>
          <div style={{ height: '1px', background: 'var(--border-color)', margin: '4px 0' }} />

          <div style={{ padding: '0.4rem 0.6rem 0.2rem', fontSize: '0.7rem', fontWeight: 600, color: 'var(--text-secondary)', textTransform: 'uppercase', letterSpacing: '0.5px' }}>
            代码实时看护
          </div>
          <button
            type="button"
            onClick={() => goTo('/mr/list')}
            className={`btn ${isActive('/mr/list') ? 'btn-primary' : 'btn-secondary'}`}
            style={{ justifyContent: 'flex-start', width: '100%' }}
          >
            <Eye size={16} /> MR 全览
          </button>
          <button
            type="button"
            onClick={() => goTo('/mr/hook')}
            className={`btn ${isActive('/mr/hook') ? 'btn-primary' : 'btn-secondary'}`}
            style={{ justifyContent: 'flex-start', width: '100%' }}
          >
            <Eye size={16} /> 实时MR看护
          </button>

          <div style={{ height: '1px', background: 'var(--border-color)', margin: '4px 0' }} />

          <div style={{ padding: '0.4rem 0.6rem 0.2rem', fontSize: '0.7rem', fontWeight: 600, color: 'var(--text-secondary)', textTransform: 'uppercase', letterSpacing: '0.5px' }}>
            代码仓与分支管控
          </div>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/dashboard')}
            className={`btn ${isActive('/managed-repos/dashboard') ? 'btn-primary' : 'btn-secondary'}`}
            style={{ justifyContent: 'flex-start', width: '100%', fontSize: '0.85rem' }}
          >
            <LayoutDashboard size={15} /> 管控 Dashboard
          </button>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/hub')}
            className={`btn ${isActive('/managed-repos/hub') ? 'btn-primary' : 'btn-secondary'}`}
            style={{ justifyContent: 'flex-start', width: '100%', fontSize: '0.85rem' }}
          >
            <Server size={15} /> 代码仓大盘
          </button>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/approvals')}
            className={`btn ${isActive('/managed-repos/approvals') ? 'btn-primary' : 'btn-secondary'}`}
            style={{ justifyContent: 'flex-start', width: '100%', fontSize: '0.85rem' }}
          >
            <FileText size={15} /> 审批管理中心
          </button>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/branch-health')}
            className={`btn ${isActive('/managed-repos/branch-health') ? 'btn-primary' : 'btn-secondary'}`}
            style={{ justifyContent: 'flex-start', width: '100%', fontSize: '0.85rem' }}
          >
            <Activity size={15} /> 分支健康与清理
          </button>

          <div style={{ height: '1px', background: 'var(--border-color)', margin: '4px 0' }} />

          <div style={{ padding: '0.4rem 0.6rem 0.2rem', fontSize: '0.7rem', fontWeight: 600, color: 'var(--text-secondary)', textTransform: 'uppercase', letterSpacing: '0.5px' }}>
            管理中心
          </div>
          <button
            type="button"
            onClick={() => goTo('/pipeline-config')}
            className={`btn ${isActive('/pipeline-config') ? 'btn-primary' : 'btn-secondary'}`}
            style={{ justifyContent: 'flex-start', width: '100%' }}
          >
            <Activity size={16} /> 构建与流水线管理
          </button>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/compliance')}
            className={`btn ${isActive('/managed-repos/compliance') ? 'btn-primary' : 'btn-secondary'}`}
            style={{ justifyContent: 'flex-start', width: '100%', fontSize: '0.85rem' }}
          >
            <Shield size={15} /> 代码仓合规基线配置
          </button>
        </nav>
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 16, borderTop: '1px solid var(--border-color)', paddingTop: 20 }}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
          <span style={{ fontSize: 14, fontWeight: 600 }}>{user.name}</span>
          <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{user.email}</span>
        </div>
        <button type="button" onClick={onLogout} className="btn btn-secondary btn-small" style={{ width: '100%' }}>
          <LogOut size={14} /> 退出系统
        </button>
      </div>
    </aside>
  );
};
