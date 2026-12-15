import { Plus } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { probeTimings, type ProbeDraft, type ServiceDraft } from "../form-model"
import type { LocationQuota } from "../quota"
import { FormField, FormSelect, QuotaField, RemoveButton } from "./form-fields"

function OrderedItems({ id, label, items, onChange }: {
  id: string
  label: string
  items: string[]
  onChange: (items: string[]) => void
}) {
  return (
    <fieldset id={id} tabIndex={-1} className="min-w-0 space-y-2">
      <legend className="font-medium">{label}</legend>
      {items.map((item, index) => (
        <div key={index} className="flex gap-1">
          <Input aria-label={`${label} ${index + 1}`} value={item} className="font-mono" spellCheck={false}
            onChange={(event) => onChange(items.with(index, event.target.value))} />
          <RemoveButton label={`移除${label} ${index + 1}`} onClick={() => onChange(items.toSpliced(index, 1))} />
        </div>
      ))}
      <Button type="button" size="sm" variant="outline" onClick={() => onChange([...items, ""])}>
        <Plus />添加{label}
      </Button>
    </fieldset>
  )
}

function ProbeFields({ field, probe, containerPort, errors, onChange }: {
  field: "startupProbe" | "livenessProbe"
  probe?: ProbeDraft
  containerPort: string
  errors: Record<string, string>
  onChange: (probe?: ProbeDraft) => void
}) {
  const label = field === "startupProbe" ? "启动探针" : "存活探针"
  return (
    <fieldset className="min-w-0 space-y-4 border-t pt-4">
      <div className="grid gap-4 sm:grid-cols-3">
        <FormSelect id={field} label={label} value={probe?.kind ?? "off"}
          options={[
            { value: "off", label: "不启用" },
            { value: "httpGet", label: "HTTP GET" },
            { value: "tcpSocket", label: "TCP Socket" },
          ]}
          onChange={(kind) => onChange(kind === "httpGet" || kind === "tcpSocket" ? { ...probe, kind } : undefined)} />
        {probe?.kind === "httpGet" && (
          <FormField id={`${field}-path`} label="HTTP 路径" value={probe.path} placeholder="/"
            error={errors[`${field}-path`]} onChange={(path) => onChange({ ...probe, path })} />
        )}
        {probe && (
          <FormField id={`${field}-port`} label="探针端口" type="number" min={1} max={65535} value={probe.port}
            placeholder={`容器端口 ${containerPort}`} error={errors[`${field}-port`]}
            onChange={(port) => onChange({ ...probe, port })} />
        )}
      </div>
      {probe && (
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
          {probeTimings.map(({ key, label, min, max }) => (
            <FormField key={key} id={`${field}-${key}`} label={label} type="number" min={min} max={max}
              placeholder={`${min} 至 ${max}`} value={probe[key]} error={errors[`${field}-${key}`]}
              onChange={(value) => onChange({ ...probe, [key]: value })} />
          ))}
        </div>
      )}
    </fieldset>
  )
}

export function FormSettings({ draft, quota, errors, change }: {
  draft: ServiceDraft
  quota: LocationQuota
  errors: Record<string, string>
  change: (patch: Partial<ServiceDraft>) => void
}) {
  return (
    <div className="space-y-5">
      <div className="grid gap-4 sm:grid-cols-3">
        <FormField id="containerPort" label="容器端口" type="number" min={1} max={65535} required
          value={draft.containerPort} error={errors.containerPort} onChange={(containerPort) => change({ containerPort })} />
        {(["cpu", "memory"] as const).map((key) => {
          const { defaultValue, options } = quota[key]
          const value = draft[key] ?? defaultValue
          const choices = value && !options.includes(value) ? [value, ...options] : options
          return (
            <FormSelect key={key} id={key} label={key === "cpu" ? "CPU" : "内存"} value={value}
              placeholder="区域默认" error={errors[key]} onChange={(next) => change({ [key]: next })}
              options={choices.map((choice) => ({
                value: choice,
                label: `${choice}${key === "cpu" && !choice.endsWith("m") ? " vCPU" : ""}`,
              }))} />
          )
        })}
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <QuotaField id="maxInstanceRequestConcurrency" label="单实例最大并发" range={quota.maxInstanceRequestConcurrency}
          value={draft.maxInstanceRequestConcurrency} error={errors.maxInstanceRequestConcurrency}
          onChange={(maxInstanceRequestConcurrency) => change({ maxInstanceRequestConcurrency })} />
        <QuotaField id="timeoutSeconds" label="请求超时（秒）" range={quota.timeoutSeconds}
          value={draft.timeoutSeconds} error={errors.timeoutSeconds} onChange={(timeoutSeconds) => change({ timeoutSeconds })} />
        <OrderedItems id="command" label="入口命令" items={draft.command} onChange={(command) => change({ command })} />
        <OrderedItems id="args" label="参数" items={draft.args} onChange={(args) => change({ args })} />
      </div>
      {(["startupProbe", "livenessProbe"] as const).map((field) => (
        <ProbeFields key={field} field={field} probe={draft[field]} containerPort={draft.containerPort} errors={errors}
          onChange={(probe) => change({ [field]: probe })} />
      ))}
    </div>
  )
}
