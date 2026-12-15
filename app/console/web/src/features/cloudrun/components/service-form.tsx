import { useEffect, useRef, useState, type FormEvent } from "react"
import { ChevronDown, Plus } from "lucide-react"
import type { CreateServiceRequest, Service, UpdateServiceRequest } from "@plateau/api/plateau/cloudrun/v1"
import { ServiceName } from "@plateau/api/plateau/cloudrun/v1/service.crud"

import { Button } from "@/components/ui/button"
import { Label } from "@/components/ui/label"
import { Switch } from "@/components/ui/switch"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Textarea } from "@/components/ui/textarea"
import { buildServiceRequest, initialServiceDraft, type ServiceDraft } from "../form-model"
import { type availableLocations, locationQuota } from "../quota"
import { Choices, FieldError, FormField, FormSelect, IngressChoices, QuotaField } from "./form-fields"
import { FormSettings } from "./form-settings"
import { FormSource, RegistryFields } from "./form-source"
import { FormVariables } from "./form-variables"
import { Endpoint } from "./status-badges"

interface ServiceFormProps {
  locations: ReturnType<typeof availableLocations>
  initialLocationId?: string
  service?: Service
  focusField?: string
  writable: boolean
  onCancel: () => void
  onSubmit: (request: CreateServiceRequest | UpdateServiceRequest) => Promise<void>
}

export function ServiceForm({ locations, initialLocationId, service, focusField, writable, onCancel, onSubmit }: ServiceFormProps) {
  const [original] = useState(service)
  const [draft, setDraft] = useState(() => initialServiceDraft(original))
  const [locationId, setLocationId] = useState(() => original
    ? ServiceName.tryParse(original.name ?? "")?.location
    : (locations.find((item) => item.locationId === initialLocationId) ?? locations[0])?.locationId)
  const [text, setText] = useState("")
  const [tab, setTab] = useState(focusField === "env" ? "variables" : "settings")
  const [attempted, setAttempted] = useState(false)
  const [busy, setBusy] = useState(false)
  const registry = useRef<HTMLDetailsElement>(null)
  const advanced = useRef<HTMLDetailsElement>(null)
  const location = locations.find((item) => item.locationId === locationId)
  const quota = locationQuota(location, original?.template?.container)
  const min = draft.minInstanceCount ?? quota.minInstanceCount.defaultValue
  const max = draft.maxInstanceCount ?? quota.maxInstanceCount.defaultValue
  const internal = draft.ingress === "INGRESS_TRAFFIC_INTERNAL_ONLY"
  const { errors, request } = buildServiceRequest(draft, location, original, quota)
  if (text.trim()) errors["env-import"] = "请先导入或清空 .env 内容。"
  const firstError = Object.keys(errors)[0]
  const unchanged = !!original && !firstError && !request
  const disabled = !writable || busy || !location || unchanged

  useEffect(() => {
    if (!focusField || !writable) return
    const frame = requestAnimationFrame(() => {
      const field = document.getElementById(focusField) ?? document.getElementById(focusField.replace(/-port$/, ""))
      const details = field?.closest("details")
      if (details) details.open = true
      field?.focus({ preventScroll: true })
      field?.scrollIntoView({ block: "center" })
    })
    return () => cancelAnimationFrame(frame)
  }, [focusField, writable])

  function change(patch: Partial<ServiceDraft>) {
    setDraft((current) => ({ ...current, ...patch }))
  }

  function reset() {
    setDraft(initialServiceDraft(original))
    setText("")
    setAttempted(false)
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (disabled) return
    if (firstError) {
      setAttempted(true)
      const form = event.currentTarget
      const target = () => form.querySelector<HTMLElement>(`#${firstError}`)
      const field = target()
      if (registry.current?.contains(field)) {
        registry.current.open = true
      } else if (advanced.current && (!field || advanced.current.contains(field))) {
        advanced.current.open = true
        setTab(firstError.startsWith("env-") ? "variables" : "settings")
      }
      requestAnimationFrame(() => {
        const field = target()
        field?.focus()
        field?.scrollIntoView({ block: "center" })
      })
      return
    }
    if (!request) return
    setBusy(true)
    try {
      await onSubmit(request)
      reset()
    } catch {
      return
    } finally {
      setBusy(false)
    }
  }

  return (
    <form autoComplete="off" noValidate onSubmit={submit} aria-busy={busy}
      className="grid min-w-0 items-start gap-6 text-sm lg:grid-cols-[minmax(0,1fr)_16rem] xl:grid-cols-[minmax(0,1fr)_18rem] xl:gap-8">
      <fieldset className="min-w-0 space-y-5" disabled={!writable || busy}>
        <FormSource image={draft.image} error={attempted || draft.image ? errors.image : undefined}
          onChange={(image) => change({ image })} />
        <details ref={registry} className="group">
          <summary className="flex cursor-pointer list-none flex-wrap items-center gap-2 font-medium">
            <ChevronDown className="size-4 -rotate-90 group-open:rotate-0" />私有镜像仓拉取凭据
            {original?.hasRegistryAuth && <span className="text-[13px] text-muted-foreground">已配置拉取凭据</span>}
          </summary>
          <RegistryFields configured={!!original?.hasRegistryAuth} auth={draft.registryAuth} errors={errors}
            onChange={(registryAuth) => change({ registryAuth })} />
        </details>

        <section className="space-y-4 border-t pt-5">
          <h2 className="text-lg font-semibold">基础配置</h2>
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField id="serviceId" label="服务 ID" value={draft.serviceId} disabled={!!original} required
              placeholder="my-service" autoCapitalize="none" spellCheck={false} className="font-mono"
              error={attempted || draft.serviceId ? errors.serviceId : undefined} onChange={(serviceId) => change({ serviceId })} />
            <FormSelect id="location" label="部署区域" value={locationId} disabled={!!original || !locations.length}
              placeholder="暂无可用区域" error={!location ? "所选区域不可用。" : undefined} onChange={setLocationId}
              options={locations.map(({ locationId: value, displayName }) => ({
                value, label: displayName && displayName !== value ? `${displayName} · ${value}` : value,
              }))} />
          </div>
          <FormField id="displayName" label="显示名称" placeholder="选填" value={draft.displayName}
            error={errors.displayName} onChange={(displayName) => change({ displayName })} />
          <div className="space-y-2">
            <Label htmlFor="description">描述</Label>
            <Textarea id="description" value={draft.description} placeholder="选填" rows={2}
              aria-invalid={!!errors.description} aria-describedby={errors.description ? "description-error" : undefined}
              onChange={(event) => change({ description: event.target.value })} />
            <FieldError id="description" error={errors.description} />
          </div>
          <div className="space-y-2">
            {original ? (
              <div className="flex flex-wrap items-center gap-2">
                <span>访问网址</span>
                <Endpoint uri={original.uri} internal={original.ingress === "INGRESS_TRAFFIC_INTERNAL_ONLY"} />
              </div>
            ) : !internal && location?.metadata?.run_domain && (
              <p className="break-all text-[13px] text-muted-foreground">
                网址示例：<code>https://{errors.serviceId ? "my-service" : draft.serviceId}-&lt;标识&gt;.{location.metadata.run_domain}</code>
              </p>
            )}
            <Button variant="outline" type="button" size="sm" disabled><Plus />添加自定义网址</Button>
          </div>
        </section>

        <section className="space-y-5 border-t pt-5">
          <Choices label="结算方式">
            {["基于请求", "基于实例"].map((label) => (
              <label key={label} className="flex items-center gap-2 text-muted-foreground">
                <input type="radio" disabled />{label}
              </label>
            ))}
          </Choices>
          <h2 className="text-lg font-semibold">自动扩缩</h2>
          <div className="grid gap-4 sm:grid-cols-2">
            <QuotaField id="minInstanceCount" label="最小实例数" range={quota.minInstanceCount}
              value={draft.minInstanceCount} error={errors.minInstanceCount} onChange={(minInstanceCount) => change({ minInstanceCount })} />
            <QuotaField id="maxInstanceCount" label="最大实例数" range={quota.maxInstanceCount}
              value={draft.maxInstanceCount} error={errors.maxInstanceCount} onChange={(maxInstanceCount) => change({ maxInstanceCount })} />
          </div>
          {min !== undefined && !errors.minInstanceCount && (
            <p className="text-[13px] text-muted-foreground">{Number(min) === 0 ? "无请求时自动休眠。" : "保留运行实例，减少冷启动。"}</p>
          )}
          <IngressChoices value={draft.ingress} onChange={(ingress) => change({ ingress })} />
        </section>

        <details ref={advanced} className="group border-y py-4">
          <summary className="flex cursor-pointer list-none items-center gap-2 font-semibold">
            <ChevronDown className="size-4 -rotate-90 group-open:rotate-0" />容器配置
          </summary>
          <Tabs className="mt-3 min-w-0 gap-5" value={tab} onValueChange={setTab}>
            <div className="overflow-x-auto pb-1">
              <TabsList variant="line" aria-label="容器配置">
                <TabsTrigger value="settings">设置</TabsTrigger>
                <TabsTrigger value="variables">变量</TabsTrigger>
                <TabsTrigger value="network">网络</TabsTrigger>
                <TabsTrigger value="volumes" disabled>存储卷</TabsTrigger>
              </TabsList>
            </div>
            <TabsContent value="settings">
              <FormSettings draft={draft} quota={quota} errors={errors} change={change} />
            </TabsContent>
            <TabsContent value="variables">
              <FormVariables env={draft.env} onChange={(env) => change({ env })} text={text} onTextChange={setText}
                errors={attempted ? errors : { ...errors, "env-import": "" }} />
            </TabsContent>
            <TabsContent value="network">
              <Label className="flex items-center gap-3">
                <Switch checked={draft.h2c} onCheckedChange={(h2c) => change({ h2c })} />使用 HTTP/2 端到端（h2c）
              </Label>
            </TabsContent>
          </Tabs>
        </details>
      </fieldset>

      <aside className="min-w-0 space-y-4 rounded-lg border bg-card p-4 lg:sticky lg:top-16">
        <h2 className="text-lg font-semibold">价格摘要</h2>
        <p className="font-medium text-status-success">内测期间免费使用</p>
        <dl className="space-y-3 border-t pt-4">
          {[
            ["部署区域", location?.displayName || locationId || "暂无可用区域"],
            ["CPU", draft.cpu ?? quota.cpu.defaultValue ?? "区域默认"],
            ["内存", draft.memory ?? quota.memory.defaultValue ?? "区域默认"],
            ["实例数", `${min ?? "区域默认"} 至 ${max ?? "区域默认"}`],
            ["网络入口", internal ? "仅限内部" : "全部"],
          ].map(([label, value]) => (
            <div key={label} className="flex justify-between gap-4">
              <dt className="shrink-0 text-muted-foreground">{label}</dt>
              <dd className="break-all text-right font-medium">{value}</dd>
            </div>
          ))}
        </dl>
      </aside>

      <div className="flex min-w-0 flex-wrap items-center gap-3">
        <Button type="submit" disabled={disabled}>
          {busy ? "提交中…" : original ? "部署" : "创建服务"}
        </Button>
        <Button type="button" variant="outline" disabled={busy} onClick={() => { reset(); onCancel() }}>取消</Button>
        {unchanged && <span className="text-[13px] text-muted-foreground">配置未变更</span>}
        {errors.service && <p role="alert" tabIndex={-1} id="service" className="text-status-danger">{errors.service}</p>}
      </div>
    </form>
  )
}
