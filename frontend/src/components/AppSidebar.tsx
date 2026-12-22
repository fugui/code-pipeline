import React from 'react';
import { useLocation } from 'react-router-dom';
import {
  Activity,
  BarChart3,
  Bell,
  LayoutDashboard,
  GitBranch,
  LogOut,
  Eye,
  Shield,
  ShieldAlert,
  FileText,
  Server,
  Users,
} from 'lucide-react';
import type { User } from '../types';
import { usePipelineNavigate } from '../utils/routing';

interface AppSidebarProps {
  user: User;
  pendingReviewCount?: number;
  unreadNotificationCount?: number;
  onNavigate?: () => void;
  onLogout: () => void;
}

export const AppSidebar: React.FC<AppSidebarProps> = ({
  user,
  pendingReviewCount = 0,
  unreadNotificationCount = 0,
  onNavigate,
  onLogout,
}) => {
  const { navigateModule } = usePipelineNavigate();
  const location = useLocation();
  const path = location.pathname;

  const isActive = (target: string) => {
    if (target === '/dashboard') {
      return path === '/' || path === '/dashboard' || (path.endsWith('/dashboard') && !path.includes('/managed-repos/dashboard'));
    }
    if (target === '/managed-repos/hub') {
      return path.endsWith('/managed-repos') || path.endsWith('/managed-repos/hub');
    }
    return path.endsWith(target);
  };

  const goTo = (target: string) => {
    onNavigate?.();
    navigateModule(target);
  };

  return (
    <aside className="glass-card code-pipeline-sidebar">
      <div className="code-pipeline-sidebar__top">
        <div className="code-pipeline-sidebar__brand">
          <Activity className="code-pipeline-sidebar__brand-icon" size={24} />
          <span className="code-pipeline-sidebar__brand-title">Code-Pipeline</span>
        </div>

        <nav className="code-pipeline-sidebar__nav">
          <div className="code-pipeline-sidebar__group-title">构建与检查</div>
          <button
            type="button"
            onClick={() => goTo('/dashboard')}
            className={`btn code-pipeline-sidebar__nav-btn ${isActive('/dashboard') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <LayoutDashboard size={16} /> 仪表盘大屏
          </button>
          <button
            type="button"
            onClick={() => goTo('/repos')}
            className={`btn code-pipeline-sidebar__nav-btn ${isActive('/repos') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <GitBranch size={16} /> 流水线配置
          </button>
          <div className="code-pipeline-sidebar__divider" />

          <div className="code-pipeline-sidebar__group-title">代码实时看护</div>
          <button
            type="button"
            onClick={() => goTo('/mr/hook')}
            className={`btn code-pipeline-sidebar__nav-btn ${isActive('/mr/hook') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <Eye size={16} /> MR 实时事件流
          </button>
          <button
            type="button"
            onClick={() => goTo('/mr/gate-logs')}
            className={`btn code-pipeline-sidebar__nav-btn ${isActive('/mr/gate-logs') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <ShieldAlert size={16} /> 门禁拦截日志
          </button>

          <div className="code-pipeline-sidebar__divider" />

          <div className="code-pipeline-sidebar__group-title">代码仓与分支管控</div>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/dashboard')}
            className={`btn code-pipeline-sidebar__nav-btn--compact ${isActive('/managed-repos/dashboard') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <LayoutDashboard size={15} /> 管控 Dashboard
          </button>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/governance')}
            className={`btn code-pipeline-sidebar__nav-btn--compact ${isActive('/managed-repos/governance') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <BarChart3 size={15} /> 治理大盘与周报
          </button>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/hub')}
            className={`btn code-pipeline-sidebar__nav-btn--compact ${isActive('/managed-repos/hub') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <Server size={15} /> 代码仓大盘
          </button>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/approvals')}
            className={`btn code-pipeline-sidebar__nav-btn--compact ${isActive('/managed-repos/approvals') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <FileText size={15} />
            <span className="code-pipeline-sidebar__nav-label">审批管理中心</span>
            {pendingReviewCount > 0 && (
              <span className="code-pipeline-sidebar__badge">{pendingReviewCount}</span>
            )}
          </button>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/branch-health')}
            className={`btn code-pipeline-sidebar__nav-btn--compact ${isActive('/managed-repos/branch-health') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <Activity size={15} /> 分支健康与清理
          </button>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/notifications')}
            className={`btn code-pipeline-sidebar__nav-btn--compact ${isActive('/managed-repos/notifications') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <Bell size={15} />
            <span className="code-pipeline-sidebar__nav-label">站内通知中心</span>
            {unreadNotificationCount > 0 && (
              <span className="code-pipeline-sidebar__badge">{unreadNotificationCount}</span>
            )}
          </button>

          <div className="code-pipeline-sidebar__divider" />

          <div className="code-pipeline-sidebar__group-title">管理中心</div>
          <button
            type="button"
            onClick={() => goTo('/pipeline-config')}
            className={`btn code-pipeline-sidebar__nav-btn ${isActive('/pipeline-config') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <Activity size={16} /> 构建与流水线管理
          </button>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/compliance')}
            className={`btn code-pipeline-sidebar__nav-btn--compact ${isActive('/managed-repos/compliance') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <Shield size={15} /> 代码仓合规基线配置
          </button>
          <button
            type="button"
            onClick={() => goTo('/managed-repos/committers')}
            className={`btn code-pipeline-sidebar__nav-btn--compact ${isActive('/managed-repos/committers') ? 'btn-primary' : 'btn-secondary'}`}
          >
            <Users size={15} /> Committer 管理
          </button>
        </nav>
      </div>

      <div className="code-pipeline-sidebar__footer">
        <div className="code-pipeline-sidebar__user">
          <span className="code-pipeline-sidebar__user-name">{user.name}</span>
          <span className="code-pipeline-sidebar__user-email">{user.email}</span>
        </div>
        <button type="button" onClick={onLogout} className="btn btn-secondary btn-small code-pipeline-sidebar__logout-btn">
          <LogOut size={14} /> 退出系统
        </button>
      </div>
    </aside>
  );
};
