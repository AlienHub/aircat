import { useEffect, useId, useRef } from 'react'
import * as Select from '@radix-ui/react-select'
import { AlertCircle, Check, ChevronDown, KeyRound, LoaderCircle, X } from 'lucide-react'

const buttonVariants = { outline: '', primary: ' primary' }

export function Button({ variant = 'outline', className = '', type = 'button', ...props }) {
  return <button type={type} className={`button${buttonVariants[variant]}${className ? ` ${className}` : ''}`} {...props} />
}

export function IconButton({ label, className = '', ...props }) {
  return <button type="button" className={`icon-button${className ? ` ${className}` : ''}`}
    aria-label={label} title={label} {...props} />
}

export function TextField({ label, ...props }) {
  return <label className="text-field">{label}<input {...props} /></label>
}

export function StatusTag({ children, attention = false }) {
  return <span className={`status-tag${attention ? ' attention' : ''}`}>{children}</span>
}

export function RequireConnection({ resource, reconnect, credentials }) {
  if (!resource.error) return <Status icon={LoaderCircle} title="正在加载…" busy />
  if (resource.error.status === 401) {
    return <Status icon={KeyRound} title="需要访问令牌" action="输入令牌" onAction={credentials} />
  }
  return <Status icon={AlertCircle} title="暂时无法加载" message={resource.error.message} action="重试" onAction={reconnect} />
}

export function Status({ icon: Icon, title, message, action, onAction, busy }) {
  return <div className="status" role="status">
    <Icon className={busy ? 'spinner' : ''} size={24} aria-hidden />
    <h2>{title}</h2>
    {message ? <p>{message}</p> : null}
    {onAction ? <Button onClick={onAction}>{action}</Button> : null}
  </div>
}

export function Dialog({ title, onClose, children }) {
  const ref = useRef(null)
  const label = useId()

  useEffect(() => {
    const dialog = ref.current
    dialog.showModal()
    return () => dialog.close()
  }, [])

  return <dialog ref={ref} aria-labelledby={label} onCancel={(event) => { event.preventDefault(); onClose() }}
    onClick={(event) => { if (event.target === event.currentTarget) onClose() }}>
    <div className="dialog-content">
      <div className="dialog-title">
        <h2 id={label}>{title}</h2>
        <IconButton label="关闭" onClick={onClose}><X size={17} /></IconButton>
      </div>
      {children}
    </div>
  </dialog>
}

export function SelectField({ label, value, options, onValueChange, disabled, placeholder }) {
  const id = useId()

  return <div className="select-field">
    <label htmlFor={id}>{label}</label>
    <Select.Root value={value} onValueChange={onValueChange} disabled={disabled || !options.length}>
      <Select.Trigger id={id} className="select-trigger">
        <Select.Value placeholder={placeholder} />
        <Select.Icon asChild><ChevronDown size={15} /></Select.Icon>
      </Select.Trigger>
      <Select.Content className="select-menu" position="popper" sideOffset={5}>
        <Select.Viewport className="select-viewport">
          {options.map((option) => <Select.Item key={option.value} value={option.value} className="select-option">
            <Select.ItemText>{option.label}</Select.ItemText>
            <Select.ItemIndicator asChild><Check size={15} /></Select.ItemIndicator>
          </Select.Item>)}
        </Select.Viewport>
      </Select.Content>
    </Select.Root>
  </div>
}

export function Results({ title, children, actions }) {
  return <section className="panel">
    <header className="panel-heading"><h2>{title}</h2>{actions}</header>
    {children}
  </section>
}

export function Notice({ children, error = false }) {
  return children ? <p className={`notice${error ? ' notice-error' : ''}`} role={error ? 'alert' : 'status'}>{children}</p> : null
}
