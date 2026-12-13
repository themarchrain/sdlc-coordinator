export type BuildInfo = { commit: string | null; time: string }

function twoDigits(value: number): string {
  return String(value).padStart(2, '0')
}

export function formatBuildLabel({ commit, time }: BuildInfo): string {
  const date = new Date(time)
  const stamp = `${date.getFullYear()}-${twoDigits(date.getMonth() + 1)}-${twoDigits(date.getDate())} ${twoDigits(date.getHours())}:${twoDigits(date.getMinutes())}`
  return `BUILD ${commit ?? 'unknown'} (${stamp})`
}
