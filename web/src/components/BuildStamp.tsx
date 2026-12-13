import { formatBuildTime, REPOSITORY_URL, type BuildInfo } from '../app/buildInfo'

export function BuildStamp({ build = __BUILD__ }: { build?: BuildInfo }) {
  return (
    <footer className="build-stamp">
      BUILD{' '}
      {build.commit ? (
        <a href={`${REPOSITORY_URL}/commit/${build.commit}`} target="_blank" rel="noopener noreferrer">
          {build.commit}
        </a>
      ) : (
        'unknown'
      )}{' '}
      ({formatBuildTime(build.time)})
    </footer>
  )
}
