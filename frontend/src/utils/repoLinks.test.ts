import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  deriveBranchWebUrl,
  deriveGroupWebUrl,
  normalizeRepoWebUrl,
} from './repoLinks.ts';

describe('normalizeRepoWebUrl', () => {
  it('保留 HTTP/HTTPS 并去除尾部 .git 与斜杠', () => {
    assert.equal(
      normalizeRepoWebUrl('https://git.example.com/team/sub/app.git'),
      'https://git.example.com/team/sub/app',
    );
    assert.equal(
      normalizeRepoWebUrl('http://192.168.56.18:9080/org/demo.git/'),
      'http://192.168.56.18:9080/org/demo',
    );
  });

  it('HTTP 为空时自动将 SSH/SCP 地址转换为 HTTPS', () => {
    assert.equal(
      normalizeRepoWebUrl('', 'git@git.example.com:team/sub/app.git'),
      'https://git.example.com/team/sub/app',
    );
    assert.equal(
      normalizeRepoWebUrl(null, 'ssh://git@git.example.com:2222/team/app.git'),
      'https://git.example.com/team/app',
    );
  });

  it('拒绝非法协议与空值', () => {
    assert.equal(normalizeRepoWebUrl('', ''), '');
    assert.equal(normalizeRepoWebUrl(undefined, null), '');
    assert.equal(normalizeRepoWebUrl('javascript:alert(1)'), '');
    assert.equal(normalizeRepoWebUrl('not-a-url'), '');
  });
});

describe('deriveGroupWebUrl', () => {
  it('支持单层组、嵌套组及反向代理路径前缀', () => {
    assert.equal(
      deriveGroupWebUrl('https://git.example.com/team/app.git'),
      'https://git.example.com/team',
    );
    assert.equal(
      deriveGroupWebUrl('https://git.example.com/org/sub/infra/app.git'),
      'https://git.example.com/org/sub/infra',
    );
    assert.equal(
      deriveGroupWebUrl('http://192.168.56.18:9080/codehub/org/app'),
      'http://192.168.56.18:9080/codehub/org',
    );
    assert.equal(
      deriveGroupWebUrl('', 'git@git.example.com:team/sub/app.git'),
      'https://git.example.com/team/sub',
    );
  });

  it('路径段数不足两段或非法地址返回空字符串', () => {
    assert.equal(deriveGroupWebUrl('https://git.example.com/only-one'), '');
    assert.equal(deriveGroupWebUrl('https://git.example.com/'), '');
    assert.equal(deriveGroupWebUrl(''), '');
  });
});

describe('deriveBranchWebUrl', () => {
  it('生成分支浏览 URL 并对含斜杠与空格的分支名正确编码', () => {
    assert.equal(
      deriveBranchWebUrl('https://git.example.com/team/app.git', 'feature/login-v2'),
      'https://git.example.com/team/app/-/tree/feature/login-v2',
    );
    assert.equal(
      deriveBranchWebUrl('https://git.example.com/team/app', 'release/my branch'),
      'https://git.example.com/team/app/-/tree/release/my%20branch',
    );
    assert.equal(
      deriveBranchWebUrl('', 'master', 'git@git.example.com:team/app.git'),
      'https://git.example.com/team/app/-/tree/master',
    );
  });

  it('缺失仓库地址或分支名时返回空字符串', () => {
    assert.equal(deriveBranchWebUrl('', 'master'), '');
    assert.equal(deriveBranchWebUrl('https://git.example.com/team/app', ''), '');
  });
});
