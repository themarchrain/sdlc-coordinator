import { formatBuildLabel, type BuildInfo } from '../app/buildInfo'

export function BuildStamp({ build = __BUILD__ }: { build?: BuildInfo }) {
  return <footer className="build-stamp">{formatBuildLabel(build)}</footer>
}
