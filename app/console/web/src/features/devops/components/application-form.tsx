import type { UseQueryResult } from "@tanstack/react-query"
import { Link, useNavigate } from "@tanstack/react-router"
import { Box, ExternalLink, FileCode2, GitBranch, Layers, Plus, Server, Trash2, Workflow } from "lucide-react"
import { useMemo, useState, type SubmitEvent } from "react"
import { toast } from "sonner"
import type { Application, DeliveryTarget } from "@plateau/api/plateau/devops/v1"
import { ApplicationUpdateFields } from "@plateau/api/plateau/devops/v1/application.crud"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"
import { buildUpdatePatch } from "@servora/proto-utils/crud"

import { PageHeader } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { FieldError, FormField } from "@/features/cloudrun/components/form-fields"
import { RequestError } from "@/features/cloudrun/components/status-badges"
import { useDevOpsLocations, useDevOpsWriter, useEnvs, useRepoConns } from "@/features/devops/api"
import { devopsResourceIdPattern, extractApplicationId, extractEnvId, extractRepoConnId } from "@/features/devops/model"
import { cn } from "@/lib/utils"
import { DeleteApplicationDialog } from "./application-dialogs"
import { EnvFormDialog } from "./env-dialogs"
import { ManifestSnippetDialog } from "./manifest-snippet-dialog"
import { RepoConnFormDialog } from "./repo-conn-dialogs"

const deliveryModes = [
  {
    id: "argocd",
    icon: Layers,
    label: "Argo CD GitOps",
    badge: "内置",
    description: "自动同步仓库中的标准 Kubernetes 清单、Kustomize 或 Helm Chart。",
    active: true,
  },
  {
    id: "host",
    icon: Server,
    label: "主机 / 云资源",
    badge: "后续支持",
    description: "面向普通服务器或云主机环境交付容器与基础设施。",
    active: false,
  },
  {
    id: "external",
    icon: Workflow,
    label: "外部编排",
    badge: "后续支持",
    description: "对接自部署的第三方应用编排与交付通道。",
    active: false,
  },
] as const

const sources = [
  { git: true, icon: GitBranch, label: "从 Git 仓库导入", description: "使用流水线构建镜像，可按需开启持续部署。" },
  { git: false, icon: Box, label: "部署已有镜像", description: "由外部构建镜像，在部署清单中指定镜像地址和版本。" },
]

interface Draft {
  original?: Application
  applicationId: string
  displayName: string
  git: boolean
  sourceRepo: string
  contextDir: string
  artifactRepo: string
  deploy: boolean
  targets: (Required<DeliveryTarget> & { key: number })[]
}

function targetDraft(key: number, target?: DeliveryTarget) {
  return {
    key,
    env: target?.env ?? "",
    connRef: target?.connRef ?? "",
    targetRevision: target?.targetRevision || "HEAD",
    path: target?.path ?? "",
    autoSync: target?.autoSync ?? true,
  }
}

function initialDraft(original?: Application): Draft {
  const targets = original?.delivery?.targets
  return {
    original,
    applicationId: extractApplicationId(original?.name),
    displayName: original?.displayName ?? "",
    git: !original || Boolean(original.source?.connRef),
    sourceRepo: original?.source?.connRef ?? "",
    contextDir: original?.source?.contextDir ?? "",
    artifactRepo: original?.artifact?.repo ?? "",
    deploy: Boolean(targets?.length),
    targets: targets?.length ? targets.map((target, index) => targetDraft(index, target)) : [targetDraft(0)],
  }
}

type RepoField = "source" | number

function repoFieldId(field: RepoField) {
  return field === "source" ? "source-repo" : `target-${field}-repo`
}

function envFieldId(key: number) {
  return `target-${key}-env`
}

function RepositoryField({ projectId, field, options, value, error, disabled, onChange, onConnect }: {
  projectId: string
  field: RepoField
  options: ReadonlyMap<string, string>
  value: string
  error?: string
  disabled: boolean
  onChange: (value: string) => void
  onConnect: (field: RepoField) => void
}) {
  const id = repoFieldId(field)
  const canSelect = options.size > 0 || Boolean(value)
  return (
    <div className="min-w-0 space-y-2">
      <div className="flex items-center justify-between gap-2">
        <Label htmlFor={id}>{field === "source" ? "源码仓库" : "部署仓库"}</Label>
        {value && (
          <Link
            to="/projects/$projectId/devops/settings/repositories"
            params={{ projectId }}
            search={{ repo: value }}
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex items-center gap-1 text-[13px] text-brand hover:underline"
          >
            查看连接<ExternalLink className="size-3.5" aria-hidden />
          </Link>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {canSelect ? (
          <Select value={value} onValueChange={onChange} disabled={disabled}>
            <SelectTrigger id={id} className="w-full min-w-0 flex-1 basis-48" aria-invalid={!!error}
              aria-describedby={error ? `${id}-error` : undefined}>
              <SelectValue placeholder="选择仓库连接">
                <span className="truncate">{options.get(value) ?? value}</span>
              </SelectValue>
            </SelectTrigger>
            <SelectContent position="popper" className="max-w-(--radix-select-trigger-width)">
              {Array.from(options, ([repo, label]) => (
                <SelectItem key={repo} value={repo}><span className="truncate">{label}</span></SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : (
          <span className="text-[13px] text-muted-foreground">暂无仓库连接</span>
        )}
        <Button type="button" id={canSelect ? undefined : id} variant="outline" disabled={disabled}
          aria-label={canSelect ? undefined : `连接新仓库：${field === "source" ? "源码仓库" : "部署仓库"}`}
          aria-describedby={!canSelect && error ? `${id}-error` : undefined}
          onClick={() => onConnect(field)}>
          <Plus aria-hidden />连接新仓库
        </Button>
      </div>
      <FieldError id={id} error={error} />
    </div>
  )
}

function EnvField({ targetKey, options, value, error, disabled, onChange, onCreate }: {
  targetKey: number
  options: ReadonlyMap<string, string>
  value: string
  error?: string
  disabled: boolean
  onChange: (value: string) => void
  onCreate: (key: number) => void
}) {
  const id = envFieldId(targetKey)
  const canSelect = options.size > 0 || Boolean(value)
  return (
    <div className="min-w-0 space-y-2">
      <Label htmlFor={id}>部署环境</Label>
      <div className="flex flex-wrap items-center gap-2">
        {canSelect ? (
          <Select value={value} onValueChange={onChange} disabled={disabled}>
            <SelectTrigger id={id} className="w-full min-w-0 flex-1 basis-48" aria-invalid={!!error}
              aria-describedby={error ? `${id}-error` : undefined}>
              <SelectValue placeholder="选择部署环境">
                <span className="truncate">{options.get(value) ?? value}</span>
              </SelectValue>
            </SelectTrigger>
            <SelectContent position="popper" className="max-w-(--radix-select-trigger-width)">
              {Array.from(options, ([envId, label]) => (
                <SelectItem key={envId} value={envId}><span className="truncate">{label}</span></SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : (
          <span className="text-[13px] text-muted-foreground">暂无可用环境</span>
        )}
        <Button type="button" id={canSelect ? undefined : id} variant="outline" disabled={disabled}
          aria-describedby={!canSelect && error ? `${id}-error` : undefined}
          onClick={() => onCreate(targetKey)}>
          <Plus aria-hidden />新建环境
        </Button>
      </div>
      <FieldError id={id} error={error} />
    </div>
  )
}

function isRelativeDirectory(path: string) {
  if (path.startsWith("/")) return false
  let depth = 0
  for (const part of path.split("/")) {
    if (!part || part === ".") continue
    depth += part === ".." ? -1 : 1
    if (depth < 0) return false
  }
  return true
}

function validate(draft: Draft) {
  const errors: Record<string, string> = {}
  if (!draft.original && !devopsResourceIdPattern.test(draft.applicationId.trim())) {
    errors.applicationId = "限 1 至 40 位小写字母、数字和连字符，以字母开头，不能以连字符结尾。"
  }
  if (draft.git) {
    if (!draft.sourceRepo) errors[repoFieldId("source")] = "请选择或连接源码仓库。"
    if (!isRelativeDirectory(draft.contextDir.trim())) errors.contextDir = "请填写仓库内的相对路径。"
    const repo = draft.artifactRepo.trim()
    if (repo && (/\s|:\/\//.test(repo) || /^\/+$/.test(repo))) {
      errors.artifactRepo = "请输入镜像仓库路径，不含协议和空格。"
    }
  }
  if (!draft.git || draft.deploy) {
    const names = new Set<string>()
    for (const target of draft.targets) {
      const prefix = `target-${target.key}`
      const name = target.env.trim()
      if (!name) {
        errors[envFieldId(target.key)] = "请选择或新建部署环境。"
      } else if (!devopsResourceIdPattern.test(name)) {
        errors[envFieldId(target.key)] = "环境 ID 格式无效。"
      } else if (names.has(name)) {
        errors[envFieldId(target.key)] = "环境不能重复选择。"
      }
      if (name) names.add(name)
      if (!target.connRef) errors[repoFieldId(target.key)] = "请选择或连接部署仓库。"
      const path = target.path.trim()
      if (!path || !isRelativeDirectory(path)) {
        errors[`${prefix}-path`] = "请填写仓库内的清单目录，根目录填 .。"
      }
    }
  }
  return errors
}

function applicationFields(draft: Draft) {
  const repo = draft.artifactRepo.trim()
  const delivery = !draft.git || draft.deploy
  return {
    displayName: draft.displayName.trim() || undefined,
    source: draft.git ? { connRef: draft.sourceRepo, contextDir: draft.contextDir.trim() || undefined } : undefined,
    // Only remove the build output when switching away from a source repository.
    ...(draft.git || draft.original?.source ? { artifact: draft.git && repo ? { repo } : undefined } : {}),
    delivery: delivery ? {
      targets: draft.targets.map((target) => ({
        env: target.env.trim(),
        connRef: target.connRef,
        targetRevision: target.targetRevision.trim() || "HEAD",
        path: target.path.trim(),
        autoSync: target.autoSync,
      })),
    } : undefined,
  }
}

export function ApplicationForm({ projectId, applicationQuery }: {
  projectId: string
  applicationQuery?: UseQueryResult<Application>
}) {
  const navigate = useNavigate()
  const writer = useDevOpsWriter(projectId)
  const repos = useRepoConns(projectId)
  const envs = useEnvs(projectId)
  const locations = useDevOpsLocations(projectId)
  const application = applicationQuery?.data

  const repoOptions = useMemo(() => {
    const options = new Map<string, string>()
    for (const conn of repos.data ?? []) {
      const id = extractRepoConnId(conn.name)
      options.set(id, conn.displayName && conn.displayName !== id ? `${conn.displayName} · ${id}` : id)
    }
    return options
  }, [repos.data])

  const locationLabels = useMemo(() => {
    const map = new Map<string, string>()
    for (const loc of locations.data ?? []) {
      map.set(loc.locationId, loc.displayName || loc.locationId)
    }
    return map
  }, [locations.data])

  const envOptions = useMemo(() => {
    const options = new Map<string, string>()
    for (const item of envs.data ?? []) {
      const id = extractEnvId(item.name)
      const locLabel = item.location ? (locationLabels.get(item.location) ?? item.location) : ""
      const label = [
        item.displayName && item.displayName !== id ? item.displayName : null,
        id,
        locLabel || null,
      ].filter(Boolean).join(" · ")
      options.set(id, label)
    }
    return options
  }, [envs.data, locationLabels])

  // Follow the latest server snapshot until the first edit, then keep its etag with the draft.
  const initial = useMemo(() => initialDraft(application), [application])
  const [edits, setEdits] = useState<Draft>()
  const draft = edits ?? initial
  const [connecting, setConnecting] = useState<RepoField | null>(null)
  const [creatingEnvForKey, setCreatingEnvForKey] = useState<number | null>(null)
  const [snippetOpen, setSnippetOpen] = useState(false)
  const [deleting, setDeleting] = useState<Application>()
  const [attempted, setAttempted] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const deploy = !draft.git || draft.deploy
  const disabled = submitting || !writer.writable || Boolean(applicationQuery && !draft.original?.etag)
  const errors: Record<string, string> = attempted ? validate(draft) : {}

  function change(patch: Partial<Draft>) {
    setEdits({ ...draft, ...patch })
  }

  function changeTarget(key: number, patch: Partial<DeliveryTarget>) {
    change({ targets: draft.targets.map((target) => target.key === key ? { ...target, ...patch } : target) })
  }

  function selectRepo(field: RepoField, connRef: string) {
    if (field === "source") change({ sourceRepo: connRef })
    else changeTarget(field, { connRef })
  }

  function reset() {
    setEdits(undefined)
    setAttempted(false)
  }

  async function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault()
    if (disabled) return
    const firstError = Object.keys(attempted ? errors : validate(draft))[0]
    if (firstError) {
      setAttempted(true)
      document.getElementById(firstError)?.focus()
      return
    }
    const fields = applicationFields(draft)
    setSubmitting(true)
    try {
      if (draft.original) {
        const { body, updateMask, hasChanges } = buildUpdatePatch(ApplicationUpdateFields, draft.original, fields)
        if (hasChanges) {
          await writer.updateApplication({
            application: { name: draft.original.name, etag: draft.original.etag, ...body },
            updateMask,
          })
          toast.success("已保存应用设置")
        }
        reset()
      } else {
        const created = await writer.createApplication({
          parent: ProjectName.format({ project: projectId }),
          applicationId: draft.applicationId.trim(),
          application: fields,
        })
        toast.success("已创建应用")
        await navigate({
          to: "/projects/$projectId/devops/applications/$applicationId/overview",
          params: { projectId, applicationId: extractApplicationId(created.name) },
          replace: true,
        })
      }
    } catch {
      // The writer shows the mapped error. Keep the draft for correction.
    } finally {
      setSubmitting(false)
    }
  }

  function repository(field: RepoField, value: string) {
    return (
      <RepositoryField projectId={projectId} field={field} options={repoOptions} value={value}
        disabled={disabled} error={errors[repoFieldId(field)]} onConnect={setConnecting}
        onChange={(id) => selectRepo(field, id)} />
    )
  }

  const title = applicationQuery ? "应用设置" : "新建应用"
  if (applicationQuery?.isError || repos.isError || applicationQuery?.isPending || repos.isPending) {
    return (
      <div className="space-y-5">
        <PageHeader title={title} />
        {applicationQuery?.isError && <RequestError error={applicationQuery.error} retry={applicationQuery.refetch} />}
        {repos.isError && <RequestError error={repos.error} retry={repos.refetch} />}
        {(applicationQuery?.isPending || repos.isPending) && <p role="status" className="text-sm">正在加载应用配置…</p>}
      </div>
    )
  }

  return (
    <div className="min-w-0 space-y-5">
      <PageHeader title={title} />
      {deploy && envs.isError && <RequestError error={envs.error} retry={envs.refetch} />}
      <form noValidate autoComplete="off" onSubmit={submit} aria-busy={submitting} className="max-w-4xl space-y-5 text-sm">
        <fieldset disabled={disabled} className="min-w-0 space-y-5">
          <fieldset className="grid min-w-0 gap-3 sm:grid-cols-2">
            <legend className="mb-3 text-lg font-semibold">应用来源</legend>
            {sources.map(({ git, label, description, icon: Icon }) => (
              <label key={label} className={cn(
                "flex items-start gap-3 rounded-lg border p-4 has-focus-visible:ring-2 has-focus-visible:ring-ring",
                disabled ? "cursor-not-allowed" : "cursor-pointer",
                draft.git === git ? "border-primary bg-primary/5" : "bg-card"
              )}>
                <Icon aria-hidden className={cn("mt-0.5 size-4 shrink-0", draft.git === git && "text-brand")} />
                <span className="grow space-y-1">
                  <span className="block font-medium">{label}</span>
                  <span className="block text-[13px] text-muted-foreground">{description}</span>
                </span>
                <input type="radio" name="application-source" aria-label={label} className="mt-1 accent-primary"
                  checked={draft.git === git} onChange={() => change({ git })} />
              </label>
            ))}
          </fieldset>
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField id="applicationId" label="应用 ID" required disabled={!!application}
              placeholder="例如 hello-app" maxLength={40} className="font-mono" spellCheck={false}
              value={draft.applicationId} error={errors.applicationId} onChange={(applicationId) => change({ applicationId })} />
            <FormField id="displayName" label="显示名称" placeholder="选填" maxLength={64}
              value={draft.displayName} onChange={(displayName) => change({ displayName })} />
          </div>
          {draft.git && (
            <section className="space-y-4 border-t pt-5">
              <h2 className="text-lg font-semibold">持续集成</h2>
              {repository("source", draft.sourceRepo)}
              <div className="grid gap-4 sm:grid-cols-2">
                <FormField id="contextDir" label="构建目录" placeholder="默认使用仓库根目录" maxLength={512}
                  value={draft.contextDir} error={errors.contextDir} onChange={(contextDir) => change({ contextDir })} />
                <FormField id="artifactRepo" label="镜像仓库路径" placeholder="留空使用默认路径" maxLength={512}
                  value={draft.artifactRepo} error={errors.artifactRepo} onChange={(artifactRepo) => change({ artifactRepo })} />
              </div>
            </section>
          )}
          <section className="space-y-4 border-t pt-5">
            <div className="flex items-center gap-3">
              <h2 className="text-lg font-semibold">持续部署</h2>
              {draft.git && (
                <Switch aria-label="开启持续部署" disabled={disabled} checked={draft.deploy}
                  onCheckedChange={(deploy) => change({ deploy })} />
              )}
            </div>
            {deploy && (
              <>
                <div className="space-y-2">
                  <span className="block text-[13px] font-medium text-foreground">交付方式</span>
                  <div className="grid gap-3 sm:grid-cols-3">
                    {deliveryModes.map(({ id: modeId, icon: Icon, label, badge, description, active }) => (
                      <div
                        key={modeId}
                        aria-disabled={!active}
                        className={cn(
                          "rounded-lg border p-3.5",
                          active
                            ? "border-primary bg-primary/5"
                            : "cursor-not-allowed border-border bg-muted/30 opacity-65"
                        )}
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
                            <Icon aria-hidden="true" className={cn("size-4 shrink-0", active ? "text-brand" : "text-muted-foreground")} />
                            <span>{label}</span>
                          </span>
                          <span className={cn(
                            "rounded-sm px-1.5 py-0.5 text-xs font-medium",
                            active ? "bg-primary/10 text-brand" : "bg-muted text-muted-foreground"
                          )}>
                            {badge}
                          </span>
                        </div>
                        <p className="mt-1.5 text-xs leading-relaxed text-muted-foreground">{description}</p>
                      </div>
                    ))}
                  </div>
                </div>
                {envs.isPending && <p role="status">正在加载项目环境…</p>}
                {draft.targets.map((target, index) => {
                  const id = `target-${target.key}`
                  const pathError = errors[`${id}-path`]
                  return (
                    <fieldset key={target.key} className={cn("min-w-0 space-y-4", index > 0 && "border-t pt-4")}>
                      <legend className="sr-only">部署环境 {index + 1}</legend>
                      <EnvField
                        targetKey={target.key}
                        options={envOptions}
                        value={target.env}
                        disabled={disabled}
                        error={errors[envFieldId(target.key)]}
                        onChange={(env) => changeTarget(target.key, { env })}
                        onCreate={setCreatingEnvForKey}
                      />
                      {repository(target.key, target.connRef)}
                      <div className="grid gap-4 sm:grid-cols-2">
                        <div className="min-w-0 space-y-2">
                          <div className="flex items-center justify-between gap-2">
                            <Label htmlFor={`${id}-path`}>清单目录</Label>
                            <button
                              type="button"
                              onClick={() => setSnippetOpen(true)}
                              className="inline-flex items-center gap-1 text-[13px] text-brand hover:underline"
                            >
                              <FileCode2 className="size-3.5" aria-hidden="true" />
                              <span>清单示例</span>
                            </button>
                          </div>
                          <Input
                            id={`${id}-path`}
                            required
                            placeholder="例如 deploy/overlays/dev"
                            maxLength={512}
                            value={target.path}
                            onChange={(event) => changeTarget(target.key, { path: event.target.value })}
                            aria-invalid={!!pathError}
                            aria-describedby={pathError ? `${id}-path-error` : undefined}
                          />
                          <FieldError id={`${id}-path`} error={pathError} />
                        </div>
                        <FormField id={`${id}-revision`} label="分支或标签" placeholder="HEAD" maxLength={256}
                          value={target.targetRevision} onChange={(targetRevision) => changeTarget(target.key, { targetRevision })} />
                      </div>
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <Label className="gap-2">
                          <Switch disabled={disabled} checked={target.autoSync}
                            onCheckedChange={(autoSync) => changeTarget(target.key, { autoSync })} />
                          自动同步清单变更
                        </Label>
                        {draft.targets.length > 1 && (
                          <Button type="button" variant="ghost" size="sm" className="text-muted-foreground hover:text-status-danger"
                            onClick={() => change({ targets: draft.targets.filter((item) => item.key !== target.key) })}>
                            <Trash2 aria-hidden />移除环境
                          </Button>
                        )}
                      </div>
                    </fieldset>
                  )
                })}
                <Button type="button" variant="outline" onClick={() => {
                  const nextKey = draft.targets[draft.targets.length - 1].key + 1
                  change({ targets: [...draft.targets, targetDraft(nextKey)] })
                }}>
                  <Plus aria-hidden />添加环境
                </Button>
              </>
            )}
          </section>
        </fieldset>
        <div className="flex flex-wrap items-center justify-end gap-2 border-t pt-4">
          {!writer.writable && <span className="mr-auto text-[13px] text-muted-foreground">当前为只读模式</span>}
          {application ? (
            <Button type="button" variant="outline" disabled={!edits || submitting} onClick={reset}>放弃修改</Button>
          ) : (
            <Button asChild variant="outline">
              <Link to="/projects/$projectId/devops/applications" params={{ projectId }} disabled={submitting}>取消</Link>
            </Button>
          )}
          <Button type="submit" disabled={disabled || (!!application && !edits)}>
            {submitting ? "正在提交…" : application ? "保存设置" : "创建应用"}
          </Button>
        </div>
      </form>
      {application && writer.writable && (
        <section className="flex max-w-4xl flex-wrap items-center justify-between gap-4 border-t pt-5">
          <div className="space-y-1">
            <h2 className="text-lg font-semibold">删除应用</h2>
            <p className="text-[13px] text-muted-foreground">解除仓库和部署关联，不删除共享的仓库连接或环境。</p>
          </div>
          <Button type="button" variant="destructive" disabled={submitting || !application.etag}
            onClick={() => setDeleting(application)}>
            <Trash2 aria-hidden />删除应用
          </Button>
        </section>
      )}
      {connecting !== null && (
        <RepoConnFormDialog key={connecting} projectId={projectId}
          purpose={connecting === "source" ? "source" : "delivery"}
          onCreated={(conn) => selectRepo(connecting, extractRepoConnId(conn.name))}
          onClose={() => {
            setConnecting(null)
            requestAnimationFrame(() => document.getElementById(repoFieldId(connecting))?.focus())
          }} />
      )}
      {creatingEnvForKey !== null && (
        <EnvFormDialog projectId={projectId} open
          onCreated={(created) => changeTarget(creatingEnvForKey, { env: extractEnvId(created.name) })}
          onOpenChange={(open) => {
            if (!open) {
              const focusKey = creatingEnvForKey
              setCreatingEnvForKey(null)
              requestAnimationFrame(() => document.getElementById(envFieldId(focusKey))?.focus())
            }
          }} />
      )}
      <ManifestSnippetDialog
        open={snippetOpen}
        onOpenChange={setSnippetOpen}
        applicationId={draft.applicationId}
        artifactRepo={draft.artifactRepo || draft.original?.artifact?.repo}
      />
      {deleting && (
        <DeleteApplicationDialog projectId={projectId} application={deleting} open
          onOpenChange={(open) => { if (!open) setDeleting(undefined) }}
          onDeleted={() => void navigate({
            to: "/projects/$projectId/devops/applications", params: { projectId }, replace: true,
          })} />
      )}
    </div>
  )
}
