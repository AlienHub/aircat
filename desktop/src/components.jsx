import { Button as BaseButton } from '@base-ui/react/button'
import { Checkbox } from '@base-ui/react/checkbox'
import { Dialog as BaseDialog } from '@base-ui/react/dialog'
import { Input } from '@base-ui/react/input'
import { Select } from '@base-ui/react/select'
import { Toggle } from '@base-ui/react/toggle'
import { ToggleGroup } from '@base-ui/react/toggle-group'
import { Tooltip } from '@base-ui/react/tooltip'
import { AlertCircle, Check, ChevronDown, KeyRound, LoaderCircle, X } from 'lucide-react'

export function Button({ variant = 'outline', className = '', type = 'button', ...props }) {
  const variantClass = variant === 'primary' ? 'button primary' : variant === 'plain' ? '' : 'button'
  const classes = [variantClass, className].filter(Boolean).join(' ')
  return <BaseButton type={type} className={classes} {...props} />
}

export function IconButton({ label, className = '', ...props }) {
  return <Button className={`icon-button${className ? ` ${className}` : ''}`}
    aria-label={label} title={label} {...props} />
}

export function TextField({ label, ref, ...props }) {
  return <label className="text-field">{label}<Input ref={ref} {...props} /></label>
}

export function CheckField({ label, checked, onCheckedChange, disabled }) {
  return <label className="check-field">
    <Checkbox.Root className="check-box" checked={checked} onCheckedChange={onCheckedChange} disabled={disabled}>
      <Checkbox.Indicator><Check size={12} /></Checkbox.Indicator>
    </Checkbox.Root>
    {label}
  </label>
}

export function StatusTag({ children, attention = false, tone, tip }) {
  const kind = tone || (attention ? 'warn' : '')
  const className = `status-tag${kind ? ` ${kind}` : ''}`
  if (!tip) return <span className={className}>{children}</span>
  return <Tooltip.Root>
    <Tooltip.Trigger className={className} type="button">{children}</Tooltip.Trigger>
    <Tooltip.Portal>
      <Tooltip.Positioner side="bottom" align="end" sideOffset={6}>
        <Tooltip.Popup className="tooltip-popup">{tip}</Tooltip.Popup>
      </Tooltip.Positioner>
    </Tooltip.Portal>
  </Tooltip.Root>
}

export function RequireConnection({ resource, reconnect, credentials }) {
  if (!resource.error) return <Status icon={LoaderCircle} title="正在加载…" busy />
  if (resource.error.status === 401) {
    return <Status icon={KeyRound} title="需要访问令牌" action="输入令牌" onAction={credentials} />
  }
  return <Status icon={AlertCircle} title="暂时无法加载" message={resource.error.message} action="重试" onAction={reconnect} tone="danger" />
}

export function Status({ icon: Icon, title, message, action, onAction, busy, tone }) {
  return <div className={`status${tone ? ` ${tone}` : ''}`} role="status">
    <Icon className={busy ? 'spinner' : ''} size={24} aria-hidden />
    <h2>{title}</h2>
    {message ? <p>{message}</p> : null}
    {onAction ? <Button onClick={onAction}>{action}</Button> : null}
  </div>
}

export function Dialog({ title, onClose, children }) {
  return <BaseDialog.Root open onOpenChange={(open) => { if (!open) onClose() }}>
    <BaseDialog.Portal>
      <BaseDialog.Backdrop className="dialog-backdrop" />
      <BaseDialog.Popup className="dialog-popup">
        <div className="dialog-content">
          <div className="dialog-title">
            <BaseDialog.Title>{title}</BaseDialog.Title>
            <BaseDialog.Close className="icon-button" aria-label="关闭"><X size={17} /></BaseDialog.Close>
          </div>
          {children}
        </div>
      </BaseDialog.Popup>
    </BaseDialog.Portal>
  </BaseDialog.Root>
}

export function SelectField({ label, value, options, onValueChange, disabled, placeholder }) {
  return <Select.Root value={value} onValueChange={onValueChange} disabled={disabled || !options.length} items={options}>
    <div className="select-field">
      <Select.Label>{label}</Select.Label>
      <Select.Trigger className="select-trigger">
        <Select.Value placeholder={placeholder} />
        <Select.Icon><ChevronDown size={15} /></Select.Icon>
      </Select.Trigger>
    </div>
    <Select.Portal>
      <Select.Positioner className="select-positioner" sideOffset={5} alignItemWithTrigger={false}>
        <Select.Popup className="select-menu">
          <Select.List className="select-viewport">
            {options.map((option) => <Select.Item key={option.value} value={option.value} className="select-option">
              <Select.ItemText>{option.label}</Select.ItemText>
              <Select.ItemIndicator><Check size={15} /></Select.ItemIndicator>
            </Select.Item>)}
          </Select.List>
        </Select.Popup>
      </Select.Positioner>
    </Select.Portal>
  </Select.Root>
}

export function Segmented({ label, value, onValueChange, options }) {
  return <ToggleGroup className="segmented" aria-label={label} value={[value]} onValueChange={(next) => { if (next[0]) onValueChange(next[0]) }}>
    {options.map((option) => <Toggle key={option.value} value={option.value}>{option.label}</Toggle>)}
  </ToggleGroup>
}

export function Results({ title, children, actions }) {
  return <section className="panel">
    {title || actions ? <header className="panel-heading">{title ? <h2>{title}</h2> : null}{actions}</header> : null}
    {children}
  </section>
}

export function Notice({ children, error = false }) {
  return children ? <p className={`notice${error ? ' notice-error' : ''}`} role={error ? 'alert' : 'status'}>{children}</p> : null
}
