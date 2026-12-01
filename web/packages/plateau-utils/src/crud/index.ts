export class ResourceNameError extends Error {
  override readonly name = "ResourceNameError";

  constructor(message: string) {
    super(message);
  }
}

export type FieldCollection =
  | readonly string[]
  | Readonly<Record<string, string>>;

export type FieldOf<Fields extends FieldCollection> =
  Fields extends readonly (infer Field extends string)[]
    ? Field
    : Fields extends Readonly<Record<string, infer Field extends string>>
      ? Field
      : never;

export type FieldKeyOf<Fields extends FieldCollection> =
  Fields extends readonly (infer Field extends string)[]
    ? Field
    : Fields extends Readonly<Record<infer Key extends string, string>>
      ? Key
      : never;

function fieldEntries(
  fields: FieldCollection,
): ReadonlyArray<readonly [string, string]> {
  return Array.isArray(fields)
    ? fields.map((field) => [field, field] as const)
    : Object.entries(fields as Readonly<Record<string, string>>);
}

function fieldValues(fields: FieldCollection): readonly string[] {
  return fieldEntries(fields).map(([, path]) => path);
}

function allowedFields(fields: FieldCollection): ReadonlySet<string> {
  return new Set(fieldValues(fields));
}

/**
 * Builds a comma-separated Proto FieldMask from fields present on values.
 * Presence is based on own keys, so an explicit `undefined` still selects a
 * field and can represent a Clear intent at the caller boundary.
 */
export function makeUpdateMask<
  const Fields extends FieldCollection,
  Values extends Partial<Record<FieldKeyOf<Fields>, unknown>>,
>(fields: Fields, values: Values): string {
  const entries = fieldEntries(fields);
  const allowedKeys = new Set(entries.map(([key]) => key));
  const selected = new Set(Object.keys(values));
  const unknown = [...selected].filter((field) => !allowedKeys.has(field));
  if (unknown.length > 0) {
    throw new RangeError(`unknown update field: ${unknown.join(", ")}`);
  }
  return entries
    .filter(([key]) => selected.has(key))
    .map(([, path]) => path)
    .join(",");
}

export interface BuildUpdatePatchOptions<Key extends string> {
  /**
   * Fields where `""`, `null`, or `undefined` express an explicit Clear intent:
   * the field path is kept in `updateMask` when changed, while omitted from `body`
   * so backend CRUD ClearHelper clears the column to NULL/fallback.
   */
  clearableFields?: readonly Key[];
}

export type UpdatePatchBody<Values extends Record<string, unknown>> = {
  [K in keyof Values]?: Exclude<Values[K], null>;
};

export interface UpdatePatchResult<Values extends Record<string, unknown>> {
  body: UpdatePatchBody<Values>;
  updateMask: string;
  hasChanges: boolean;
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return false;
  }
  const proto = Object.getPrototypeOf(value);
  return proto === Object.prototype || proto === null;
}

function valuesEqual(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) return true;
  if (a instanceof Date && b instanceof Date) {
    return a.getTime() === b.getTime();
  }
  if (Array.isArray(a) && Array.isArray(b)) {
    if (a.length !== b.length) return false;
    return a.every((item, index) => valuesEqual(item, b[index]));
  }
  if (isPlainObject(a) && isPlainObject(b)) {
    const keysA = Object.keys(a).filter((key) => a[key] !== undefined);
    const keysB = Object.keys(b).filter((key) => b[key] !== undefined);
    if (keysA.length !== keysB.length) return false;
    return keysA.every(
      (key) => Object.hasOwn(b, key) && valuesEqual(a[key], b[key]),
    );
  }
  return false;
}

function normalizePatchValue(value: unknown, clearable: boolean): unknown {
  if (clearable && (value === "" || value === null || value === undefined)) {
    return undefined;
  }
  return value;
}

/**
 * Diffs `current` against `initial` using generated `*UpdateFields` and returns
 * a minimal update payload + canonical `updateMask`.
 * Fields listed in `clearableFields` with empty/null values stay in `updateMask`
 * and are omitted from `body` to trigger backend `ClearHelper`.
 */
export function buildUpdatePatch<
  const Fields extends FieldCollection,
  Values extends Partial<Record<FieldKeyOf<Fields>, unknown>>,
>(
  fields: Fields,
  initial: Readonly<Partial<Record<FieldKeyOf<Fields>, unknown>>>,
  current: Readonly<Values>,
  options: BuildUpdatePatchOptions<FieldKeyOf<Fields>> = {},
): UpdatePatchResult<Values> {
  const entries = fieldEntries(fields);
  const allowedKeys = new Set(entries.map(([key]) => key));
  const clearableSet = new Set<string>(options.clearableFields ?? []);

  for (const key of Object.keys(current)) {
    if (!allowedKeys.has(key)) {
      throw new RangeError(`unknown update field: ${key}`);
    }
  }
  for (const key of clearableSet) {
    if (!allowedKeys.has(key)) {
      throw new RangeError(`unknown clearable field: ${key}`);
    }
  }

  const maskValues: Record<string, unknown> = {};
  const body: Record<string, unknown> = {};
  const initialRecord = initial as Record<string, unknown>;
  const currentRecord = current as Record<string, unknown>;

  for (const [key] of entries) {
    if (!Object.hasOwn(currentRecord, key)) continue;
    const clearable = clearableSet.has(key);
    const prev = normalizePatchValue(initialRecord[key], clearable);
    const next = normalizePatchValue(currentRecord[key], clearable);
    if (valuesEqual(prev, next)) continue;

    maskValues[key] = next;
    if (next !== undefined) {
      body[key] = next;
    }
  }

  const updateMask = makeUpdateMask(
    fields,
    maskValues as Partial<Record<FieldKeyOf<Fields>, unknown>>,
  );
  return {
    body: body as UpdatePatchBody<Values>,
    updateMask,
    hasChanges: updateMask.length > 0,
  };
}

export type FilterOperator = "=" | "!=" | "<" | "<=" | ">" | ">=" | ":";

const filterOperators: Record<FilterOperator, true> = {
  "=": true,
  "!=": true,
  "<": true,
  "<=": true,
  ">": true,
  ">=": true,
  ":": true,
};

const rawFilterValueSymbol: unique symbol = Symbol("RawFilterValue");

export type RawFilterValue = Readonly<{
  [rawFilterValueSymbol]: true;
  text: string;
}>;

/** Use for validated enum symbols or AIP functions such as duration("5s"). */
export function rawFilterValue(text: string): RawFilterValue {
  if (text.length === 0) {
    throw new RangeError("raw filter value must not be empty");
  }
  return Object.freeze({ [rawFilterValueSymbol]: true as const, text });
}

/**
 * Compile-time checked enum filter value helper.
 * Prefer `enumFilterValue<PostStatus>(status)` over raw strings so generated enum renames fail typecheck.
 */
export function enumFilterValue<T extends string>(value: T): RawFilterValue {
  return rawFilterValue(value);
}

const stringMatchValueSymbol: unique symbol = Symbol("StringMatchValue");

export type StringMatchValueKind = "prefix" | "suffix" | "contains";

export type StringMatchValue = Readonly<{
  [stringMatchValueSymbol]: true;
  kind: StringMatchValueKind;
  value: string;
}>;

function stringMatchValue(
  kind: StringMatchValueKind,
  value: string,
): StringMatchValue {
  return Object.freeze({
    [stringMatchValueSymbol]: true as const,
    kind,
    value,
  });
}

/** Builds a typed string prefix filter value. */
export function filterPrefix(value: string): StringMatchValue {
  return stringMatchValue("prefix", value);
}

/** Builds a typed string suffix filter value. */
export function filterSuffix(value: string): StringMatchValue {
  return stringMatchValue("suffix", value);
}

/** Builds a typed string contains filter value. */
export function filterContains(value: string): StringMatchValue {
  return stringMatchValue("contains", value);
}

export type FilterValue =
  | string
  | number
  | bigint
  | boolean
  | Date
  | null
  | RawFilterValue
  | StringMatchValue;

export type FilterExpression<Field extends string> =
  | Readonly<{
      field: Field;
      operator: FilterOperator;
      value: FilterValue;
    }>
  | Readonly<{ and: readonly FilterExpression<Field>[] }>
  | Readonly<{ or: readonly FilterExpression<Field>[] }>;

/** Serializes a typed expression into the AIP-160 filter text accepted by CRUD. */
export function buildFilter<const Fields extends FieldCollection>(
  fields: Fields,
  expression?: FilterExpression<FieldOf<Fields>> | null,
): string | undefined {
  if (expression == null) return undefined;
  return renderFilter(expression, allowedFields(fields));
}

function renderFilter(
  expression: FilterExpression<string>,
  fields: ReadonlySet<string>,
): string {
  if ("field" in expression) {
    if (!fields.has(expression.field)) {
      throw new RangeError(`unknown filter field: ${expression.field}`);
    }
    if (!Object.hasOwn(filterOperators, expression.operator)) {
      throw new RangeError(
        `unsupported filter operator: ${String(expression.operator)}`,
      );
    }
    if (
      expression.value === null &&
      !["=", "!="].includes(expression.operator)
    ) {
      throw new RangeError("null filter values only support = and !=");
    }
    if (
      isStringMatchValue(expression.value) &&
      expression.operator !== "=" &&
      expression.operator !== "!="
    ) {
      throw new RangeError(
        "typed wildcard filter values only support = and !=",
      );
    }
    return `${expression.field} ${expression.operator} ${renderFilterValue(expression.value)}`;
  }
  const [operator, children] =
    "and" in expression
      ? (["AND", expression.and] as const)
      : (["OR", expression.or] as const);
  if (children.length === 0) {
    throw new RangeError(`${operator} filter group must not be empty`);
  }
  return `(${children.map((child) => renderFilter(child, fields)).join(` ${operator} `)})`;
}

function renderFilterValue(value: FilterValue): string {
  if (value === null) return "null";
  if (typeof value === "string") {
    return JSON.stringify(escapeWildcardLiteral(value));
  }
  if (typeof value === "boolean" || typeof value === "bigint") {
    return value.toString();
  }
  if (typeof value === "number") {
    if (!Number.isFinite(value)) {
      throw new RangeError("filter numbers must be finite");
    }
    return value.toString();
  }
  if (value instanceof Date) {
    if (Number.isNaN(value.getTime())) {
      throw new RangeError("filter date must be valid");
    }
    return `timestamp(${JSON.stringify(value.toISOString())})`;
  }
  if (isStringMatchValue(value)) {
    return renderStringMatchValue(value);
  }
  return value.text;
}

function isStringMatchValue(value: FilterValue): value is StringMatchValue {
  return (
    typeof value === "object" &&
    value !== null &&
    stringMatchValueSymbol in value
  );
}

function escapeWildcardLiteral(value: string): string {
  return value.replaceAll("\\", "\\\\").replaceAll("*", "\\*");
}

function renderStringMatchValue(value: StringMatchValue): string {
  if (value.value.length === 0) return JSON.stringify("*");
  const literal = escapeWildcardLiteral(value.value);
  switch (value.kind) {
    case "prefix":
      return JSON.stringify(`${literal}*`);
    case "suffix":
      return JSON.stringify(`*${literal}`);
    case "contains":
      return JSON.stringify(`*${literal}*`);
  }
}

export type OrderDirection = "asc" | "desc";

export type OrderTerm<Field extends string> = Readonly<{
  field: Field;
  direction?: OrderDirection;
}>;

/** Serializes typed terms into canonical AIP-132 order_by text. */
export function buildOrderBy<const Fields extends FieldCollection>(
  fields: Fields,
  terms?: readonly OrderTerm<FieldOf<Fields>>[] | null,
): string | undefined {
  if (terms == null || terms.length === 0) return undefined;
  const allowed = allowedFields(fields);
  const seen = new Set<string>();
  return terms
    .map(({ field, direction = "asc" }) => {
      if (!allowed.has(field)) {
        throw new RangeError(`unknown order field: ${field}`);
      }
      if (seen.has(field)) {
        throw new RangeError(`duplicate order field: ${field}`);
      }
      seen.add(field);
      return direction === "desc" ? `${field} desc` : field;
    })
    .join(",");
}

export type Pager = Readonly<{
  pageToken?: string;
  exhausted: boolean;
}>;

export const firstPage: Pager = Object.freeze({ exhausted: false });

/** Returns the state for the response's next page without mutating prior state. */
export function advancePager(nextPageToken?: string | null): Pager {
  return nextPageToken
    ? Object.freeze({ pageToken: nextPageToken, exhausted: false })
    : Object.freeze({ exhausted: true });
}

/** Applies the current token to a cloned request object. */
export function applyPager<Request extends Readonly<Record<string, unknown>>>(
  pager: Pager,
  request: Request,
): Request & { pageToken?: string } {
  const next = { ...request } as Request & { pageToken?: string };
  if (pager.pageToken === undefined) {
    delete next.pageToken;
  } else {
    next.pageToken = pager.pageToken;
  }
  return next;
}

export type CursorPaginationState = Readonly<{
  currentPageIndex: number;
  cursorStack: readonly string[];
  nextPageToken: string;
  pageSize: number;
  totalSize: number;
}>;

export interface CursorPageResponse {
  itemCount: number;
  nextPageToken?: string | null;
  totalSize?: string | number | bigint | null;
}

export interface ApplyCursorPageResult {
  fallbackToPreviousPage: boolean;
  state: CursorPaginationState;
}

/** Parses an AIP int64 total_size (string/number/bigint) into a safe non-negative integer. */
export function parseTotalSize(
  totalSize?: string | number | bigint | null,
): number {
  if (typeof totalSize === "bigint") {
    return totalSize >= 0n ? Number(totalSize) : 0;
  }
  if (typeof totalSize === "number") {
    return Number.isFinite(totalSize) && totalSize >= 0
      ? Math.trunc(totalSize)
      : 0;
  }
  if (typeof totalSize === "string") {
    const parsed = Number.parseInt(totalSize, 10);
    return Number.isFinite(parsed) && parsed >= 0 ? parsed : 0;
  }
  return 0;
}

function normalizePageSize(pageSize: number): number {
  return Number.isFinite(pageSize) && pageSize >= 1 ? Math.trunc(pageSize) : 20;
}

/** Creates an immutable initial state for bidirectional cursor pagination. */
export function createCursorPagination(pageSize = 20): CursorPaginationState {
  return Object.freeze({
    currentPageIndex: 0,
    cursorStack: Object.freeze([""]),
    nextPageToken: "",
    pageSize: normalizePageSize(pageSize),
    totalSize: 0,
  });
}

/** Returns the current page's cursor token, or `undefined` on the first page. */
export function currentCursorToken(
  state: CursorPaginationState,
): string | undefined {
  const token = state.cursorStack[state.currentPageIndex];
  return token && token.length > 0 ? token : undefined;
}

export function hasPrevCursorPage(state: CursorPaginationState): boolean {
  return state.currentPageIndex > 0;
}

export function hasNextCursorPage(state: CursorPaginationState): boolean {
  return state.nextPageToken.length > 0;
}

/**
 * Applies a List RPC response to cursor pagination state.
 * When `itemCount === 0` on a page past the first (e.g. after deleting the last row),
 * rolls back to the previous page and sets `fallbackToPreviousPage = true`.
 */
export function applyCursorPage(
  state: CursorPaginationState,
  response: CursorPageResponse,
): ApplyCursorPageResult {
  const safeTotal = parseTotalSize(response.totalSize);
  if (response.itemCount === 0 && state.currentPageIndex > 0) {
    const prevIndex = state.currentPageIndex - 1;
    return {
      fallbackToPreviousPage: true,
      state: Object.freeze({
        ...state,
        currentPageIndex: prevIndex,
        cursorStack: Object.freeze(state.cursorStack.slice(0, prevIndex + 1)),
        nextPageToken: "",
        totalSize: safeTotal,
      }),
    };
  }
  return {
    fallbackToPreviousPage: false,
    state: Object.freeze({
      ...state,
      nextPageToken: response.nextPageToken ?? "",
      totalSize: safeTotal,
    }),
  };
}

/** Advances to the next cursor page, or returns `null` when no next page exists. */
export function nextCursorPage(
  state: CursorPaginationState,
): CursorPaginationState | null {
  if (!state.nextPageToken) return null;
  const nextIndex = state.currentPageIndex + 1;
  const nextStack = [
    ...state.cursorStack.slice(0, nextIndex),
    state.nextPageToken,
  ];
  return Object.freeze({
    ...state,
    currentPageIndex: nextIndex,
    cursorStack: Object.freeze(nextStack),
    nextPageToken: "",
  });
}

/** Steps back to the previous cursor page, or returns `null` on the first page. */
export function prevCursorPage(
  state: CursorPaginationState,
): CursorPaginationState | null {
  if (state.currentPageIndex <= 0) return null;
  return Object.freeze({
    ...state,
    currentPageIndex: state.currentPageIndex - 1,
    nextPageToken: "",
  });
}

/** Resets cursor pagination to page 0, optionally changing `pageSize`. */
export function resetCursorPagination(
  state: CursorPaginationState,
  pageSize?: number,
): CursorPaginationState {
  return createCursorPagination(pageSize ?? state.pageSize);
}
