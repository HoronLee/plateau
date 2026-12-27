import type { AuditRelativeTimePresetKey } from '../schemas';

import dayjs from 'dayjs';
import { describe, expect, it } from 'vitest';

import {
  applyAuditCursorPageResult,
  buildAuditListRequest,
  buildAuditQuerySignature,
  buildServiceAutoCompleteOptions,
  createAuditRelativeTimeWindow,
  createDefaultAuditTimeRange,
  createInitialAuditCursorState,
  extractAuditInitialQuery,
  extractLinkedUserIdFromResource,
  formatDetailJson,
  formatServiceDisplay,
  formatShortOperation,
  getActorBadge,
  getAuditSearchFormSchema,
  hasPreciseAuditUrlQuery,
  isInvertedTimeRange,
  mergeAuditServices,
  normalizeServiceFilter,
  resolveAuditRelativeTimePreset,
  shouldExpandAuditAdvancedFilters,
  stepAuditCursorNext,
  stepAuditCursorPrev,
} from '../schemas';

describe('audit service discovery and normalization', () => {
  it('merges baseline, backend ListServices, and page services without duplicates', () => {
    const merged = mergeAuditServices(
      ['//cms.service', '//identity.service'],
      ['//mall.service', ''],
    );
    expect(merged).toEqual([
      '//admin.service',
      '//audit.service',
      '//cms.service',
      '//identity.service',
      '//mall.service',
    ]);

    const options = buildServiceAutoCompleteOptions(merged);
    expect(options).toEqual([
      { label: 'admin.service', value: 'admin.service' },
      { label: 'audit.service', value: 'audit.service' },
      { label: 'cms.service', value: 'cms.service' },
      { label: 'identity.service', value: 'identity.service' },
      { label: 'mall.service', value: 'mall.service' },
    ]);
  });

  it('normalizes bare and prefixed service inputs while respecting verbatim non-prefixed sources', () => {
    expect(normalizeServiceFilter('')).toBeUndefined();
    expect(normalizeServiceFilter('  ')).toBeUndefined();
    expect(normalizeServiceFilter('//')).toBeUndefined();
    expect(normalizeServiceFilter('identity.service')).toBe(
      '//identity.service',
    );
    expect(normalizeServiceFilter(' //cms.service ')).toBe('//cms.service');
    expect(
      normalizeServiceFilter('legacy-worker', [
        '//identity.service',
        'legacy-worker',
      ]),
    ).toBe('legacy-worker');
    expect(formatServiceDisplay('//admin.service')).toBe('admin.service');
  });
});

describe('audit list request, frozen time range, and cursor pagination', () => {
  it('keeps frozen preset timestamps identical across pagination steps', () => {
    const anchor = dayjs('2026-11-25T05:00:00.123Z');
    const frozenRange = createDefaultAuditTimeRange(anchor);

    const page1Req = buildAuditListRequest(
      'AUDIT_CATEGORY_RESOURCE',
      {
        actorType: 'human',
        outcome: 'failure',
        service: 'admin.service',
        timeRange: frozenRange,
        traceId: '  4BF92F3577B34DA6A3CE929D0E0E4736 ',
      },
      20,
      '',
    );

    const page2Req = buildAuditListRequest(
      'AUDIT_CATEGORY_RESOURCE',
      {
        actorType: 'human',
        outcome: 'failure',
        service: 'admin.service',
        timeRange: frozenRange,
        traceId: '  4BF92F3577B34DA6A3CE929D0E0E4736 ',
      },
      20,
      'cursor-page-2',
    );

    expect(page1Req).toEqual({
      actorType: 'human',
      category: 'AUDIT_CATEGORY_RESOURCE',
      endTime: '2026-11-25T05:00:00.123Z',
      pageSize: 20,
      service: '//admin.service',
      startTime: '2026-11-18T05:00:00.123Z',
      success: false,
      traceId: '4bf92f3577b34da6a3ce929d0e0e4736',
    });
    expect(page2Req.startTime).toBe(page1Req.startTime);
    expect(page2Req.endTime).toBe(page1Req.endTime);
    expect(page2Req.pageToken).toBe('cursor-page-2');

    expect(
      buildAuditQuerySignature(
        'AUDIT_CATEGORY_RESOURCE',
        { service: 'admin.service', timeRange: frozenRange },
        20,
      ),
    ).toBe(
      buildAuditQuerySignature(
        'AUDIT_CATEGORY_RESOURCE',
        { service: '//admin.service', timeRange: frozenRange },
        20,
      ),
    );
  });

  it('detects inverted time ranges and URL query auto-expansion rules', () => {
    const start = dayjs('2026-11-25T10:00:00Z');
    const end = dayjs('2026-11-25T09:00:00Z');
    expect(isInvertedTimeRange([start, end])).toBe(true);
    expect(isInvertedTimeRange([end, start])).toBe(false);

    expect(hasPreciseAuditUrlQuery({})).toBe(false);
    expect(hasPreciseAuditUrlQuery({ traceId: 'abc' })).toBe(true);
    expect(hasPreciseAuditUrlQuery({ event: 'events/ev-1' })).toBe(true);
    expect(
      shouldExpandAuditAdvancedFilters({ service: 'identity.service' }),
    ).toBe(false);
    expect(
      shouldExpandAuditAdvancedFilters({ resourceName: 'users/u-1' }),
    ).toBe(true);

    expect(
      extractAuditInitialQuery({
        actorId: ' u-1 ',
        actorType: 'human',
        service: '//identity.service',
      }),
    ).toEqual({
      actorId: 'u-1',
      actorType: 'human',
      service: 'identity.service',
    });

    expect(
      extractAuditInitialQuery({
        actorId: ' sa-01 ',
        actorType: 'service_account',
      }),
    ).toEqual({
      actorId: 'sa-01',
      actorType: 'service_account',
    });

    expect(getActorBadge('service_account')).toEqual({
      color: 'purple',
      text: '机器账号',
    });
  });

  it('advances, steps back, and falls back on empty trailing cursor page without totalSize', () => {
    const initial = createInitialAuditCursorState(20);
    const p1 = applyAuditCursorPageResult(initial, 20, 'tok-2');
    expect(p1.fallbackToPreviousPage).toBe(false);
    expect(p1.state.currentPageCount).toBe(20);
    expect(p1.state.nextPageToken).toBe('tok-2');

    const p2Pending = stepAuditCursorNext(p1.state);
    if (!p2Pending) {
      throw new Error('expected next cursor state');
    }
    expect(p2Pending.currentPageIndex).toBe(1);
    expect(p2Pending.cursorStack).toEqual(['', 'tok-2']);

    const emptyTrailing = applyAuditCursorPageResult(p2Pending, 0, '');
    expect(emptyTrailing.fallbackToPreviousPage).toBe(true);
    expect(emptyTrailing.state.currentPageIndex).toBe(0);

    const p2Loaded = applyAuditCursorPageResult(p2Pending, 5, '');
    const backToP1 = stepAuditCursorPrev(p2Loaded.state);
    expect(backToP1?.currentPageIndex).toBe(0);
    expect(backToP1?.cursorStack).toEqual(['']);
  });
});

describe('audit detail formatting and user link extraction', () => {
  it('formats detail_json safely and identifies empty objects', () => {
    expect(formatDetailJson('')).toEqual({
      formatted: '{}',
      isEmptyObject: true,
    });
    expect(formatDetailJson(' { } ')).toEqual({
      formatted: '{}',
      isEmptyObject: true,
    });
    expect(formatDetailJson('{"name":"users/u-1"}')).toEqual({
      formatted: '{\n  "name": "users/u-1"\n}',
      isEmptyObject: false,
    });
    expect(formatDetailJson('not-json')).toEqual({
      formatted: 'not-json',
      isEmptyObject: false,
    });
  });

  it('extracts short RPC operation and canonical userId from resource names', () => {
    expect(
      formatShortOperation('/plateau.admin.v1.UserService/DisableUser'),
    ).toBe('DisableUser');
    expect(formatShortOperation('GET /v1/admin/auth/callback')).toBe(
      'GET /v1/admin/auth/callback',
    );
    expect(extractLinkedUserIdFromResource('users/0195f4a1')).toBe('0195f4a1');
    expect(extractLinkedUserIdFromResource('platform/default')).toBeNull();
  });

  it('distinguishes active or preset relative windows from manual fixed ranges', () => {
    const t0 = dayjs('2026-11-28T09:00:00.000Z');
    const defaultWindow = createAuditRelativeTimeWindow('7d', t0);
    const presetMap = new Map<string, AuditRelativeTimePresetKey>();

    expect(
      resolveAuditRelativeTimePreset(
        defaultWindow.range,
        defaultWindow.window,
        presetMap,
      ),
    ).toBe('7d');

    const schema = getAuditSearchFormSchema({
      defaultTimeRange: defaultWindow.range,
      onPresetGenerated: (win) => {
        presetMap.set(`${win.startIso}|${win.endIso}`, win.presetKey);
      },
      serviceOptions: [],
    });
    const rangeField = schema.find((item) => item.fieldName === 'timeRange');
    if (rangeField?.component !== 'RangePicker') {
      throw new Error('Expected RangePicker schema for timeRange');
    }
    const presets = (rangeField.componentProps as any)?.presets as Array<{
      label: string;
      value: () => [dayjs.Dayjs, dayjs.Dayjs];
    }>;
    const oneHourPreset = presets[0];
    if (!oneHourPreset) {
      throw new Error('Expected first preset to be defined');
    }
    const oneHourRange = oneHourPreset.value();
    expect(
      resolveAuditRelativeTimePreset(
        oneHourRange,
        defaultWindow.window,
        presetMap,
      ),
    ).toBe('1h');

    // Manual fixed range must not be misclassified as a relative rolling window
    const customRange: [dayjs.Dayjs, dayjs.Dayjs] = [
      dayjs('2026-11-20T01:00:00.000Z'),
      dayjs('2026-11-20T03:00:00.000Z'),
    ];
    expect(
      resolveAuditRelativeTimePreset(
        customRange,
        defaultWindow.window,
        presetMap,
      ),
    ).toBeNull();
    expect(
      resolveAuditRelativeTimePreset(null, defaultWindow.window, presetMap),
    ).toBeNull();
  });
});
