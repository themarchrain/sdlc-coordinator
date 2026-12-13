export type BuildInfo = { commit: string | null; time: string }

export const REPOSITORY_URL = 'https://github.com/themarchrain/sdlc-coordinator'

function twoDigits(value: number): string {
  return String(value).padStart(2, '0')
}

export function formatBuildTime(time: string): string {
  const date = new Date(time)
  return `${date.getFullYear()}-${twoDigits(date.getMonth() + 1)}-${twoDigits(date.getDate())} ${twoDigits(date.getHours())}:${twoDigits(date.getMinutes())}`
}
