import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  CODEHUB_OAUTH_MESSAGE_TYPE,
  buildOAuthPopupFeatures,
  parseCodeHubOAuthPopupMessage,
} from './codehubOAuthPopup.ts';

describe('codehubOAuthPopup', () => {
  it('parseCodeHubOAuthPopupMessage 严格校验载荷并清洗 granted_resources', () => {
    assert.deepEqual(
      parseCodeHubOAuthPopupMessage({
        type: CODEHUB_OAUTH_MESSAGE_TYPE,
        status: 'success',
        granted_resources: [' CMC/demo1 ', '', 123, 'ORG/repo2'],
      }),
      {
        type: CODEHUB_OAUTH_MESSAGE_TYPE,
        status: 'success',
        granted_resources: ['CMC/demo1', 'ORG/repo2'],
      },
    );

    assert.deepEqual(
      parseCodeHubOAuthPopupMessage({
        type: CODEHUB_OAUTH_MESSAGE_TYPE,
        status: 'error',
        granted_resources: [],
      }),
      {
        type: CODEHUB_OAUTH_MESSAGE_TYPE,
        status: 'error',
      },
    );

    assert.equal(parseCodeHubOAuthPopupMessage(null), null);
    assert.equal(parseCodeHubOAuthPopupMessage('hello'), null);
    assert.equal(parseCodeHubOAuthPopupMessage({ type: 'other', status: 'success' }), null);
    assert.equal(
      parseCodeHubOAuthPopupMessage({ type: CODEHUB_OAUTH_MESSAGE_TYPE, status: 'pending' }),
      null,
    );
  });

  it('buildOAuthPopupFeatures 计算居中坐标且不包含 noopener/noreferrer', () => {
    const features = buildOAuthPopupFeatures({
      screenX: 100,
      screenY: 50,
      outerWidth: 1640,
      outerHeight: 940,
    });
    assert.equal(features, 'width=640,height=740,left=600,top=150,resizable=yes,scrollbars=yes');
    assert.equal(features.includes('noopener'), false);
    assert.equal(features.includes('noreferrer'), false);

    const fallback = buildOAuthPopupFeatures();
    assert.equal(fallback, 'width=640,height=740,left=320,top=30,resizable=yes,scrollbars=yes');
  });
});
