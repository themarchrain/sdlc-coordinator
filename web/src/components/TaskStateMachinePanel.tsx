import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import graph from '../content/task-state-machine.json'
import { TermHint } from './TermHint'

export function TaskStateMachinePanel({ status }: { status: string }) {
  const { t } = useTranslation()
  const id = useId().replace(/:/g, '')
  const arrowID = `task-state-arrow-${id}`
  const descriptionID = `task-state-description-${id}`
  const current = graph.nodes.find((node) => node.id === status)
  const labelFor = (nodeID: string) => t(`tasks:stateMachine.nodes.${nodeID}`)

  return <section className="task-state-panel" aria-label={t('tasks:stateMachine.aria')}>
    <div className="task-state-heading">
      <span className="section-label">{t('tasks:stateMachine.heading')}<TermHint title={t('tasks:stateMachine.hintTitle')} content={t('tasks:stateMachine.hintContent')} /></span>
      <span className={current ? 'task-state-current' : 'error-copy'}>
        {current ? t('tasks:stateMachine.current', { label: labelFor(current.id) }) : t('tasks:stateMachine.unknown', { status: status || 'unknown' })}
      </span>
    </div>
    <div className="task-state-scroll" role="region" aria-label={t('tasks:stateMachine.scrollAria')} tabIndex={0}>
      <svg viewBox="-44 -136 984 768" role="img" aria-label={t('tasks:stateMachine.svgTitle')} aria-describedby={descriptionID}>
        <desc id={descriptionID}>{t('tasks:stateMachine.desc')}</desc>
        <defs><marker id={arrowID} viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
          <path d="M0 0 L8 4 L0 8 Z" className="task-state-arrow" />
        </marker></defs>
        {graph.edges.map((edge) => {
          const edgeKind = 'kind' in edge ? String(edge.kind) : ''
          const edgeNote = edgeKind === 'manual_stop' ? t('tasks:stateMachine.edgeManual') : edgeKind === 'audited_recovery' ? t('tasks:stateMachine.edgeRecovery') : ''
          return <path key={`${edge.from}-${edge.to}`} d={edge.path} className={`task-state-edge${edgeKind === 'manual_stop' ? ' task-state-edge--manual-stop' : ''}`} strokeDasharray={edgeKind === 'manual_stop' ? '6 4' : undefined} markerEnd={`url(#${arrowID})`}>
            <title>{edge.from} → {edge.to}{edgeNote}</title>
          </path>
        })}
        {graph.nodes.map((node) => {
          const selected = node.id === status
          const label = labelFor(node.id)
          return <g key={node.id} transform={`translate(${node.x} ${node.y})`} role="group" aria-label={t('tasks:stateMachine.nodeAria', { label, id: node.id, current: selected ? t('tasks:stateMachine.nodeCurrent') : '' })} aria-current={selected ? 'true' : undefined} className={`task-state-node${selected ? ' task-state-node--current' : ''}`}>
            <rect width="150" height="64" rx="8" />
            <text x="14" y="26" className="task-state-node-label">{label}</text>
            <text x="14" y="46" className="task-state-node-code">{node.id}</text>
            {selected ? <text x="136" y="25" textAnchor="end" className="task-state-node-current">{t('tasks:stateMachine.currentBadge')}</text> : null}
          </g>
        })}
      </svg>
    </div>
  </section>
}
