const dateTime = new Intl.DateTimeFormat("zh-CN", {
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
})

/** Formats an ISO timestamp from the API in local time. */
export const formatTime = (iso: string) => dateTime.format(new Date(iso))

/** The time between two ISO timestamps, as "12.3 秒" or "2 分 5 秒". */
export function formatDuration(fromISO: string, toISO: string): string {
  const seconds = (Date.parse(toISO) - Date.parse(fromISO)) / 1000
  if (seconds < 60) return `${seconds.toFixed(1)} 秒`
  return `${Math.floor(seconds / 60)} 分 ${Math.round(seconds % 60)} 秒`
}
