import { useTheme } from '../theme/useTheme'

export function BrandIcon() {
  const { theme } = useTheme()
  const file = theme.isDark ? 'coordinator-mark-on-dark.svg' : 'coordinator-mark-on-light.svg'
  return <img className="brand-icon" src={`${import.meta.env.BASE_URL}brand/${file}`} alt="" aria-hidden="true" />
}
