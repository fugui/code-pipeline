import React from 'react';
import { ExternalLink } from 'lucide-react';
import { deriveGroupWebUrl, normalizeRepoWebUrl } from '../utils/repoLinks';
import './RepoExternalLink.css';

export type ExternalRepoLinkVariant = 'primary' | 'muted' | 'mono' | 'heading';

export interface ExternalRepoLinkProps {
  href?: string | null;
  label: string;
  title?: string;
  variant?: ExternalRepoLinkVariant;
  iconSize?: number;
  stopPropagation?: boolean;
  className?: string;
}

/**
 * 统一的代码仓 / 归属组 / 分支外链组件；无有效 URL 时自动降级为纯文本 span。
 */
export const ExternalRepoLink: React.FC<ExternalRepoLinkProps> = ({
  href,
  label,
  title,
  variant = 'primary',
  iconSize = 12,
  stopPropagation = false,
  className = '',
}) => {
  const safeHref = (href || '').trim();
  const isHttp = safeHref.startsWith('http://') || safeHref.startsWith('https://');
  if (!isHttp) {
    return (
      <span className={className || undefined} title={title}>
        {label}
      </span>
    );
  }

  return (
    <a
      href={safeHref}
      target="_blank"
      rel="noopener noreferrer"
      className={`code-repo-ext-link code-repo-ext-link--${variant}${className ? ` ${className}` : ''}`}
      title={title || `在新标签页打开: ${safeHref}`}
      onClick={stopPropagation ? (e) => e.stopPropagation() : undefined}
    >
      <span className="code-repo-ext-link__label">{label}</span>
      <ExternalLink size={iconSize} className="code-repo-ext-link__icon" />
    </a>
  );
};

export interface RepoAndGroupCellProps {
  repoName: string;
  groupPath?: string | null;
  httpUrl?: string | null;
  sshUrl?: string | null;
  stopPropagation?: boolean;
}

/**
 * 「代码仓 / 归属组」双行单元格：主行为代码仓外链，副行为归属代码组外链。
 */
export const RepoAndGroupCell: React.FC<RepoAndGroupCellProps> = ({
  repoName,
  groupPath,
  httpUrl,
  sshUrl,
  stopPropagation = false,
}) => {
  const repoHref = normalizeRepoWebUrl(httpUrl, sshUrl);
  const groupHref = deriveGroupWebUrl(httpUrl, sshUrl);
  const trimmedGroup = (groupPath || '').trim();

  return (
    <div className="code-repo-group-cell">
      <ExternalRepoLink
        href={repoHref}
        label={repoName}
        variant="primary"
        iconSize={12}
        stopPropagation={stopPropagation}
        title={repoHref ? `打开代码仓: ${repoHref}` : repoName}
      />
      {trimmedGroup && (
        <ExternalRepoLink
          href={groupHref}
          label={trimmedGroup}
          variant="muted"
          iconSize={11}
          stopPropagation={stopPropagation}
          className="code-repo-group-cell__sub"
          title={groupHref ? `打开代码组: ${groupHref}` : trimmedGroup}
        />
      )}
    </div>
  );
};
