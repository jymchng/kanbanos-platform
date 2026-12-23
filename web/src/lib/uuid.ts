// UUID predicates shared by the web app. Keep these in step with the server:
// internal/shared/id.IsValid accepts v4 only, while IsUUID accepts any
// canonical version/variant.

/** Canonical UUIDv4, lowercase: what the API's id.IsValid accepts. */
export const UUID_V4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

/** Any canonical UUID, case-insensitive: what id.IsUUID accepts. */
export const UUID_SHAPE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function isUuidV4(value: string): boolean {
  return UUID_V4.test(value.trim());
}

export function isUuidShape(value: string): boolean {
  return UUID_SHAPE.test(value.trim());
}
