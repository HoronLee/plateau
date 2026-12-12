import type { ComponentProps, ReactNode } from "react"
import { Trash2 } from "lucide-react"
import type { IngressTraffic } from "@plateau/api/plateau/cloudrun/v1"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import type { LocationQuota } from "../quota"

type FieldProps = {
  id: string
  label: string
  error?: string
  value?: string
  onChange: (value: string) => void
}

export function FieldError({ id, error }: { id: string; error?: string }) {
  if (!error) return null
  return <p id={`${id}-error`} role="alert" className="text-[13px] text-status-danger">{error}</p>
}

export function FormField({
  id, label, error, value, onChange, ...props
}: FieldProps & Omit<ComponentProps<"input">, keyof FieldProps>) {
  return (
    <div className="min-w-0 space-y-2">
      <Label htmlFor={id}>{label}</Label>
      <Input {...props} id={id} value={value ?? ""} onChange={(event) => onChange(event.target.value)}
        aria-invalid={!!error} aria-describedby={error ? `${id}-error` : undefined} />
      <FieldError id={id} error={error} />
    </div>
  )
}

export function FormSelect({
  id, label, error, value, onChange, disabled, options, placeholder,
}: FieldProps & {
  disabled?: boolean
  placeholder?: string
  options: { value: string; label: string }[]
}) {
  return (
    <div className="min-w-0 space-y-2">
      <Label htmlFor={id}>{label}</Label>
      <Select value={value ?? ""} onValueChange={onChange} disabled={disabled}>
        <SelectTrigger id={id} className="w-full" aria-invalid={!!error}
          aria-describedby={error ? `${id}-error` : undefined}>
          <SelectValue placeholder={placeholder} />
        </SelectTrigger>
        <SelectContent>
          {options.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
        </SelectContent>
      </Select>
      <FieldError id={id} error={error} />
    </div>
  )
}

export function QuotaField({ range, ...props }: FieldProps & { range: LocationQuota["minInstanceCount"] }) {
  return (
    <FormField {...props} type="number" min={range.min} max={range.max} step={1} placeholder="区域默认"
      value={props.value ?? range.defaultValue?.toString()} />
  )
}

export function RemoveButton({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <Button type="button" variant="ghost" size="icon" aria-label={label} title={label} onClick={onClick}
      className="text-muted-foreground hover:text-status-danger">
      <Trash2 />
    </Button>
  )
}

export function Choices({ label, children }: { label: string; children: ReactNode }) {
  return (
    <fieldset className="space-y-3">
      <legend className="font-medium">{label}</legend>
      <div className="flex flex-wrap gap-x-6 gap-y-2 accent-primary">{children}</div>
    </fieldset>
  )
}

const ingressOptions = [
  ["INGRESS_TRAFFIC_ALL", "全部"],
  ["INGRESS_TRAFFIC_INTERNAL_ONLY", "仅限内部"],
] as const

export function IngressChoices({ value, onChange }: { value?: IngressTraffic; onChange: (value: IngressTraffic) => void }) {
  return (
    <Choices label="网络入口">
      {ingressOptions.map(([ingress, label]) => (
        <label key={ingress} className="flex items-center gap-2">
          <input name="ingress" type="radio" checked={value === ingress} onChange={() => onChange(ingress)} />{label}
        </label>
      ))}
    </Choices>
  )
}
