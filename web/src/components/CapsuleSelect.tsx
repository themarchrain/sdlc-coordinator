import { DownOutlined } from '@ant-design/icons'
import { theme } from 'antd'
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'

export type CapsuleSelectOption = {
  value: string
  label: string
  triggerLabel?: string
  icon?: ReactNode
  disabled?: boolean
  reason?: string
}

type CapsuleSelectProps = {
  label: string
  value: string
  options: CapsuleSelectOption[]
  onChange: (value: string) => void
  disabled?: boolean
  leadingIcon?: ReactNode
  reasonText?: (reason: string) => string
}

export function BrainIcon() {
  return (
    <svg className="agent-brain-icon" viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M12 18V5" />
      <path d="M15 13a4.17 4.17 0 0 1-3-4 4.17 4.17 0 0 1-3 4" />
      <path d="M17.598 6.5A3 3 0 1 0 12 5a3 3 0 1 0-5.598 1.5" />
      <path d="M17.997 5.125a4 4 0 0 1 2.526 5.77" />
      <path d="M18 18a4 4 0 0 0 2-7.464" />
      <path d="M19.967 17.483A4 4 0 1 1 12 18a4 4 0 1 1-7.967-.517" />
      <path d="M6 18a4 4 0 0 1-2-7.464" />
      <path d="M6.003 5.125a4 4 0 0 0-2.526 5.77" />
    </svg>
  )
}

export function CapsuleSelect({ label, value, options, onChange, disabled = false, leadingIcon, reasonText }: CapsuleSelectProps) {
  const { token } = theme.useToken()
  const [open, setOpen] = useState(false)
  const selectedIndex = Math.max(0, options.findIndex((option) => option.value === value))
  const selected = options[selectedIndex]
  const enabledIndexes = useMemo(
    () => options.map((option, index) => (option.disabled ? -1 : index)).filter((index) => index >= 0),
    [options],
  )
  const [activeIndex, setActiveIndex] = useState(selectedIndex)
  const listboxId = useId()
  const containerRef = useRef<HTMLDivElement | null>(null)
  const triggerRef = useRef<HTMLButtonElement | null>(null)
  const optionId = (index: number) => `${listboxId}-option-${index}`

  const openMenu = () => {
    if (disabled) return
    const initial = selected && !selected.disabled ? selectedIndex : (enabledIndexes[0] ?? -1)
    setActiveIndex(initial)
    setOpen(true)
  }

  const moveActive = (step: 1 | -1) => {
    if (enabledIndexes.length === 0) return
    const position = enabledIndexes.indexOf(activeIndex)
    const nextPosition = position === -1
      ? (step === 1 ? 0 : enabledIndexes.length - 1)
      : (position + step + enabledIndexes.length) % enabledIndexes.length
    setActiveIndex(enabledIndexes[nextPosition])
  }

  const choose = (index: number) => {
    const option = options[index]
    if (!option || option.disabled) return
    onChange(option.value)
    setOpen(false)
    triggerRef.current?.focus()
  }

  useEffect(() => {
    if (disabled) setOpen(false)
  }, [disabled])

  useEffect(() => {
    if (!open) return
    const handlePointerDown = (event: PointerEvent) => {
      if (!containerRef.current?.contains(event.target as Node)) setOpen(false)
    }
    document.addEventListener('pointerdown', handlePointerDown)
    return () => document.removeEventListener('pointerdown', handlePointerDown)
  }, [open])

  const handleKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    switch (event.key) {
      case 'ArrowDown':
        event.preventDefault()
        if (open) moveActive(1)
        else openMenu()
        break
      case 'ArrowUp':
        event.preventDefault()
        if (open) moveActive(-1)
        else openMenu()
        break
      case 'Home':
        if (open) {
          event.preventDefault()
          if (enabledIndexes.length > 0) setActiveIndex(enabledIndexes[0])
        }
        break
      case 'End':
        if (open) {
          event.preventDefault()
          if (enabledIndexes.length > 0) setActiveIndex(enabledIndexes[enabledIndexes.length - 1])
        }
        break
      case 'Enter':
      case ' ':
        if (open) {
          event.preventDefault()
          choose(activeIndex)
        }
        break
      case 'Escape':
        if (open) {
          event.preventDefault()
          setOpen(false)
          triggerRef.current?.focus()
        }
        break
      case 'Tab':
        if (open) setOpen(false)
        break
    }
  }

  return (
    <div className="capsule-select" ref={containerRef}>
      <button
        ref={triggerRef}
        type="button"
        className="capsule-select__trigger"
        style={{ borderRadius: token.borderRadius }}
        aria-label={label}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listboxId : undefined}
        aria-activedescendant={open && activeIndex >= 0 ? optionId(activeIndex) : undefined}
        disabled={disabled}
        onClick={() => {
          if (open) setOpen(false)
          else openMenu()
        }}
        onKeyDown={handleKeyDown}
      >
        {leadingIcon ? <span className="capsule-select__leading" aria-hidden="true">{leadingIcon}</span> : null}
        <span className="capsule-select__value">
          {selected?.icon}
          <span>{selected?.triggerLabel ?? selected?.label ?? value}</span>
        </span>
        <DownOutlined className="capsule-select__caret" aria-hidden="true" />
      </button>
      {open ? (
        <ul className="capsule-select__menu" id={listboxId} role="listbox" aria-label={label} style={{ borderRadius: token.borderRadiusLG }}>
          {options.map((option, index) => (
            <li
              key={option.value || 'default'}
              id={optionId(index)}
              role="option"
              aria-selected={index === selectedIndex}
              aria-disabled={option.disabled ? 'true' : undefined}
              className={`capsule-select__option${index === activeIndex ? ' is-active' : ''}`}
              style={{ borderRadius: token.borderRadiusSM }}
              onMouseEnter={() => {
                if (!option.disabled) setActiveIndex(index)
              }}
              onClick={() => choose(index)}
            >
              {option.icon}
              <span className="capsule-select__option-label">{option.label}</span>
              {option.reason ? <span className="capsule-select__reason">{reasonText ? reasonText(option.reason) : option.reason}</span> : null}
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  )
}
