// must narrows a value a test knows is there. With noUncheckedIndexedAccess on,
// array and record reads are `T | undefined`; a test that indexes something it
// has just built wants a clear failure, not a silent `undefined`.
export function must<T>(v: T | undefined | null, what = 'value'): T {
  if (v === undefined || v === null) throw new Error(`${what} is missing`)
  return v
}
