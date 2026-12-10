import { uiTextOr } from '../i18n'

export type TermID = 'role' | 'runs' | 'artifacts' | 'dependencies' | 'writebacks' | 'effects' | 'inbound-events' | 'result-submissions'

export function termHint(id: TermID): string {
  return uiTextOr(`observability:terms.${id}`, '')
}
