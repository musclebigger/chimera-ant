/**
 * A new random ID, 128 bits as hex. Unlike crypto.randomUUID it works on a
 * page not served from a secure origin, such as the dev server opened by a
 * LAN address.
 */
export function newID(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("")
}
