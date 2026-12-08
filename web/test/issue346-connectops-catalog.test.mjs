import test from 'node:test';
import assert from 'node:assert/strict';
import { connectopsCatalogPanelHtml } from '../src/screens/misc.js';

test('#346 connectopsCatalogPanelHtml 渲染 official/third-party 来源与 which-path 安装留痕', () => {
  const html = connectopsCatalogPanelHtml({
    official: [
      {
        name: 'connectops-gh',
        source: 'official',
        enabled: true,
        bundledInImage: true,
        registered: true,
        whichPath: 'bundled-image',
        description: '官方 GitHub 能力连接器',
        ops: ['issue-list', 'release-list'],
      },
    ],
    thirdParty: [
      {
        name: 'connectops-ldap',
        source: 'third-party',
        enabled: true,
        bundledInImage: true,
        registered: true,
        whichPath: 'gh-release',
        version: 'v0.1.0',
        description: '第三方 LDAP 连接器',
        ops: ['user-auth', 'user-get'],
      },
      {
        name: 'connectops-custom',
        source: 'third-party',
        enabled: true,
        whichPath: 'clone-build',
        taskWorkflow: 'default-task',
        fallbackReason: '未找到 release（HTTP 404）',
        version: 'git-abcdef123456',
      },
    ],
  });

  assert.match(html, /data-catalog-item="connectops-ldap"/);
  assert.match(html, /data-catalog-source="third-party"/);
  assert.match(html, /data-which-path="gh-release"/);
  assert.match(html, /path:gh-release/);
  assert.match(html, /data-catalog-item="connectops-custom"/);
  assert.match(html, /data-which-path="clone-build"/);
  assert.match(html, /workflow:default-task/);
  assert.match(html, /data-catalog-item="connectops-gh"/);
  assert.match(html, /data-catalog-source="official"/);
});

test('#346 connectopsCatalogPanelHtml 空清单诚实提示', () => {
  const html = connectopsCatalogPanelHtml({ official: [], thirdParty: [] });
  assert.match(html, /暂无内置或第三方连接器清单条目/);
});
