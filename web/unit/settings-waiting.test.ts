import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { Setting } from '../src/lib/api/types.ts';
import { matches, savedNotice, waitingValue } from '../src/lib/settings/settings.ts';

const setting = (extra: Partial<Setting>): Setting =>
  ({
    key: 'security.session_ttl',
    section: 'security',
    label: 'Session lifetime',
    summary: 'How long a sign-in lasts.',
    env: 'ZOOMIES_SESSION_TTL',
    kind: 'duration',
    value: '168h',
    ...extra,
  }) as Setting;

// The label is the only name the page prints, so searching for it and finding
// nothing reads as "there is no such setting".
test('the search finds a setting by the name printed on the page', () => {
  assert.ok(matches(setting({}), 'Session lifetime'));
  assert.ok(matches(setting({}), 'session ttl'));
  assert.ok(matches(setting({}), 'ZOOMIES_SESSION_TTL'));
  assert.ok(matches(setting({}), 'security.session_ttl'));
});

test('every word typed has to be somewhere in the setting, in any order', () => {
  assert.ok(matches(setting({}), 'lifetime security'));
  assert.ok(!matches(setting({}), 'lifetime backup'));
  assert.ok(matches(setting({}), '   '));
});

test('the search reads the section by its heading as well as its key', () => {
  const issuer = setting({ key: 'oidc.issuer', section: 'oidc', label: 'Issuer URL' });
  assert.ok(matches(issuer, 'single sign-on issuer'));
  assert.ok(matches(issuer, 'oidc issuer'));
});

test('a waiting value is written the way the running one is', () => {
  assert.equal(waitingValue(setting({ pending: true, pending_value: '48h' })), '2d');
  assert.equal(waitingValue(setting({ pending: false })), null);
  // Cleared, with nothing underneath: the API leaves the value out.
  assert.equal(waitingValue(setting({ kind: 'string', pending: true })), 'not set');
});

test('a waiting credential says only that one is waiting', () => {
  const secret = setting({ secret: true, configured: false, pending: true });
  assert.equal(waitingValue(secret), 'changed, not shown');
});

// "It is in force now" about a value nothing is using yet is the sentence that
// stops somebody restarting.
test('the notice after a save says when it takes effect', () => {
  assert.match(savedNotice('48h', setting({ pending: true })).detail, /restart/);
  assert.match(savedNotice(null, setting({ pending: true })).detail, /restart/);
  assert.match(savedNotice('48h', setting({ pending: false })).detail, /in force now/);
  assert.match(savedNotice(null, setting({ pending: false })).detail, /file or the default/);
  assert.equal(savedNotice('48h', setting({})).title, 'Session lifetime changed');
});
