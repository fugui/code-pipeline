import React from 'react'
import { Plus } from 'lucide-react'
import type { AclRecord } from '../types'

export interface DrawerAclTabProps {
  acls: AclRecord[]
  onOpenAddAcl: () => void
}

export const DrawerAclTab: React.FC<DrawerAclTabProps> = ({ acls, onOpenAddAcl }) => {
  return (
    <div className="code-mrepo-tab-panel">
      <div className="flex-between">
        <span className="code-mrepo-acl-desc">
          以下记录了本系统成功配置并下发至 Git 托管平台的成员与群组授权明细：
        </span>
        <button
          type="button"
          onClick={onOpenAddAcl}
          className="btn btn-secondary btn-small"
          title="添加成员/群组授权记录"
        >
          <Plus size={13} /> 添加授权
        </button>
      </div>

      <div className="code-mrepo-subtable-wrap">
        <table className="table code-mrepo-subtable">
          <thead>
            <tr>
              <th>主体类型</th>
              <th>成员/群组名称</th>
              <th>本地角色/权限</th>
              <th>同步状态</th>
              <th>最后变更时间</th>
            </tr>
          </thead>
          <tbody>
            {acls.map(a => (
              <tr key={a.id}>
                <td>
                  <span className="code-badge code-badge--muted code-mrepo-acl-badge">
                    {a.principal_type === 'user' ? '👤 个人' : '👥 用户组'}
                  </span>
                </td>
                <td className="code-mrepo-acl-name">{a.principal_name}</td>
                <td>
                  {a.access_level === 50
                    ? '👑 Owner'
                    : a.access_level === 30
                      ? '🛠️ Developer'
                      : '📖 Reporter'}
                </td>
                <td>
                  <span className="code-mrepo-status-synced">🟢 已同步</span>
                </td>
                <td className="text-secondary">{a.updated_at}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}
