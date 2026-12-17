import React, { useCallback, useEffect, useState } from 'react';
import { Bell, Check, CheckCheck, ExternalLink, RefreshCw } from 'lucide-react';
import { useToast } from '@code/common';
import type { NotificationItem } from '../types';
import {
  getErrorMessage,
  listMyNotifications,
  markAllNotificationsRead,
  markNotificationRead,
} from '../api';
import { formatDateTime } from '../utils/governanceHelpers';
import { usePipelineNavigate } from '../utils/routing';
import './ManagedNotifications.css';

interface ManagedNotificationsProps {
  apiBase: string;
  token: string;
}

const CATEGORY_LABELS: Record<string, string> = {
  all: '全部分类',
  branch_claim: '分支认领',
  branch_overdue: '认领超期升级',
  exemption_expiring: '豁免即将到期',
  repo_archive: '归档审批通知',
};

function resolveSeverityTone(severity: string): 'info' | 'warning' | 'critical' {
  if (severity === 'critical') return 'critical';
  if (severity === 'warning') return 'warning';
  return 'info';
}

export const ManagedNotifications: React.FC<ManagedNotificationsProps> = ({
  apiBase,
  token,
}) => {
  const { showToast } = useToast();
  const { navigateModule } = usePipelineNavigate();

  const [items, setItems] = useState<NotificationItem[]>([]);
  const [total, setTotal] = useState(0);
  const [unreadCount, setUnreadCount] = useState(0);
  const [loading, setLoading] = useState(false);
  const [unreadOnly, setUnreadOnly] = useState(false);
  const [category, setCategory] = useState('all');
  const [page, setPage] = useState(1);
  const pageSize = 20;

  const loadNotifications = useCallback(async () => {
    setLoading(true);
    try {
      const res = await listMyNotifications(
        { unread_only: unreadOnly, category, page, page_size: pageSize },
        { apiBase, token },
      );
      setItems(Array.isArray(res.items) ? res.items : []);
      setTotal(res.total || 0);
      setUnreadCount(res.unread_count || 0);
    } catch (err) {
      showToast(getErrorMessage(err, '加载站内通知失败'), 'error');
    } finally {
      setLoading(false);
    }
  }, [apiBase, token, unreadOnly, category, page, showToast]);

  useEffect(() => {
    loadNotifications();
  }, [loadNotifications]);

  const emitBadgeRefresh = () => {
    window.dispatchEvent(new Event('pipeline:notification-updated'));
  };

  const handleMarkRead = async (item: NotificationItem) => {
    if (item.is_read) return;
    try {
      await markNotificationRead(item.id, { apiBase, token });
      emitBadgeRefresh();
      await loadNotifications();
    } catch (err) {
      showToast(getErrorMessage(err, '标记已读失败'), 'error');
    }
  };

  const handleMarkAllRead = async () => {
    try {
      const res = await markAllNotificationsRead({ apiBase, token });
      showToast(`已将 ${res.updated ?? unreadCount} 条通知标为已读`, 'success');
      emitBadgeRefresh();
      await loadNotifications();
    } catch (err) {
      showToast(getErrorMessage(err, '全部标为已读失败'), 'error');
    }
  };

  const handleOpenLink = async (item: NotificationItem) => {
    if (!item.is_read) {
      try {
        await markNotificationRead(item.id, { apiBase, token });
        emitBadgeRefresh();
      } catch {
        // 即使标记失败也不阻塞业务跳转
      }
    }
    if (item.link_path) {
      navigateModule(item.link_path);
    }
  };

  const totalPages = Math.max(1, Math.ceil(total / pageSize));

  return (
    <div className="code-notif-page">
      <div className="glass-card">
        <div className="code-notif-header">
          <div className="code-notif-title-group">
            <div className="code-notif-title-icon">
              <Bell size={22} />
            </div>
            <div>
              <h2 className="code-notif-title">站内通知中心</h2>
              <p className="code-notif-subtitle">
                集中接收未合并分支认领、认领超期升级、合规豁免到期提醒与仓库归档状态变更通知（未读 {unreadCount} 条）
              </p>
            </div>
          </div>

          <div className="code-notif-filters">
            <button
              type="button"
              onClick={loadNotifications}
              className="btn btn-secondary btn-small"
              disabled={loading}
            >
              <RefreshCw size={14} className={loading ? 'animate-spin' : ''} /> 刷新
            </button>
            <button
              type="button"
              onClick={handleMarkAllRead}
              className="btn btn-primary btn-small"
              disabled={unreadCount === 0}
            >
              <CheckCheck size={14} /> 全部标为已读
            </button>
          </div>
        </div>
      </div>

      <div className="glass-card">
        <div className="code-notif-toolbar">
          <div className="code-notif-filters">
            <button
              type="button"
              onClick={() => {
                setUnreadOnly(false);
                setPage(1);
              }}
              className={`btn btn-small ${!unreadOnly ? 'btn-primary' : 'btn-secondary'}`}
            >
              全部通知 ({total})
            </button>
            <button
              type="button"
              onClick={() => {
                setUnreadOnly(true);
                setPage(1);
              }}
              className={`btn btn-small ${unreadOnly ? 'btn-primary' : 'btn-secondary'}`}
            >
              仅看未读 ({unreadCount})
            </button>

            <select
              className="form-control"
              value={category}
              onChange={(e) => {
                setCategory(e.target.value);
                setPage(1);
              }}
              aria-label="按通知分类筛选"
            >
              {Object.entries(CATEGORY_LABELS).map(([key, label]) => (
                <option key={key} value={key}>
                  {label}
                </option>
              ))}
            </select>
          </div>
        </div>

        <div className="code-notif-list">
          {items.length === 0 ? (
            <div className="code-notif-empty">
              {loading ? '正在加载站内通知...' : '暂无符合条件的通知记录'}
            </div>
          ) : (
            items.map((item) => {
              const tone = resolveSeverityTone(item.severity);
              return (
                <div
                  key={item.id}
                  className={`code-notif-item${!item.is_read ? ' code-notif-item--unread' : ''}`}
                >
                  <div className="code-notif-item-main">
                    <div className="code-notif-item-top">
                      {!item.is_read && <span className="code-notif-unread-dot" aria-label="未读" />}
                      <span className={`code-notif-badge code-notif-badge--${tone}`}>
                        {CATEGORY_LABELS[item.category] || item.category}
                      </span>
                      <span className="code-notif-item-title">{item.title}</span>
                      <span className="code-notif-item-time">{formatDateTime(item.created_at)}</span>
                    </div>
                    <p className="code-notif-item-content">{item.content}</p>
                  </div>

                  <div className="code-notif-item-actions">
                    {!item.is_read && (
                      <button
                        type="button"
                        onClick={() => handleMarkRead(item)}
                        className="btn btn-secondary btn-small"
                      >
                        <Check size={14} /> 标为已读
                      </button>
                    )}
                    {item.link_path && (
                      <button
                        type="button"
                        onClick={() => handleOpenLink(item)}
                        className="btn btn-primary btn-small"
                      >
                        <ExternalLink size={14} /> 前往处理
                      </button>
                    )}
                  </div>
                </div>
              );
            })
          )}
        </div>

        {total > pageSize && (
          <div className="code-notif-pagination">
            <button
              type="button"
              className="btn btn-secondary btn-small"
              disabled={page <= 1}
              onClick={() => setPage((p) => Math.max(1, p - 1))}
            >
              上一页
            </button>
            <span>
              第 {page} / {totalPages} 页
            </span>
            <button
              type="button"
              className="btn btn-secondary btn-small"
              disabled={page >= totalPages}
              onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
            >
              下一页
            </button>
          </div>
        )}
      </div>
    </div>
  );
};
