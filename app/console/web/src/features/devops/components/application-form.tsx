import type { UseQueryResult } from "@tanstack/react-query"
import { Link, useNavigate } from "@tanstack/react-router"
import { Box, ExternalLink, GitBranch, Plus, Trash2 } from "lucide-react"
import { useMemo, useState, type SubmitEvent } from "react"
import { toast } from "sonner"
import type { Application, DeliveryTarget } from "@plateau/api/plateau/devops/v1"
import { ApplicationUpdateFields } from "@plateau/api/plateau/devops/v1/application.crud"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"
import { buildUpdatePatch } from "@servora/proto-utils/crud"

import { PageHeader } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { FieldError, FormField, FormSelect } from "@/features/cloudrun/components/form-fields"
import { RequestError } from "@/features/cloudrun/components/status-badges"
import { useDevOpsLocations, useDevOpsWriter, useRepoConns } from "@/features/devops/api"
import { devopsResourceIdPattern, extractApplicationId, extractRepoConnId } from "@/features/devops/model"
import { cn } from "@/lib/utils"
import { DeleteApplicationDialog } from "./application-dialogs"
import { RepoConnFormDialog } from "./repo-conn-dialogs"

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
    environment: target?.environment ?? (key === 0 ? "dev" : key === 1 ? "prod" : `env-${key + 1}`),
    location: target?.location ?? "",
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
      const name = target.environment.trim()
      if (!devopsResourceIdPattern.test(name) || name.length > 32) {
        errors[`${prefix}-env`] = "限 1 至 32 位小写字母、数字和连字符，以字母开头，不能以连字符结尾。"
      } else if (names.has(name)) {
        errors[`${prefix}-env`] = "环境名称不能重复。"
      }
      names.add(name)
      if (!target.connRef) errors[repoFieldId(target.key)] = "请选择或连接部署仓库。"
      const path = target.path.trim()
      if (!path || !isRelativeDirectory(path)) {
        errors[`${prefix}-path`] = "请填写仓库内的清单目录，根目录填 .。"
      }
    }
  }
  return errors
}

function applicationFields(draft: Draft, defaultLocation: string) {
  const repo = draft.artifactRepo.trim()
  const delivery = !draft.git || draft.deploy
  return {
    displayName: draft.displayName.trim() || undefined,
    source: draft.git ? { connRef: draft.sourceRepo, contextDir: draft.contextDir.trim() || undefined } : undefined,
    // Only remove the build output when switching away from a source repository.
    ...(draft.git || draft.original?.source ? { artifact: draft.git && repo ? { repo } : undefined } : {}),
    delivery: delivery ? {
      targets: draft.targets.map((target) => ({
        environment: target.environment.trim(),
        location: target.location || defaultLocation,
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
  const locationOptions = useMemo(() => (locations.data ?? []).map(({ locationId, displayName }) => ({
    value: locationId,
    label: displayName || locationId,
  })), [locations.data])

  // Follow the latest server snapshot until the first edit, then keep its etag with the draft.
  const initial = useMemo(() => initialDraft(application), [application])
  const [edits, setEdits] = useState<Draft>()
  const draft = edits ?? initial
  const [connecting, setConnecting] = useState<RepoField | null>(null)
  const [deleting, setDeleting] = useState<Application>()
  const [attempted, setAttempted] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const deploy = !draft.git || draft.deploy
  const disabled = submitting || !writer.writable || Boolean(applicationQuery && !draft.original?.etag)
  const defaultLocation = locationOptions[0]?.value ?? ""
  const errors: Record<string, string> = attempted ? validate(draft) : {}
  let unavailableLocation = deploy && (!locations.isSuccess || !defaultLocation)
  if (deploy && locations.isSuccess) {
    for (const { key, location } of draft.targets) {
      if (location && !locationOptions.some((item) => item.value === location)) {
        errors[`target-${key}-location`] = `区域 ${location} 不可用，请重新选择。`
        unavailableLocation = true
      }
    }
  }

  function change(patch: Partial<Draft>) {
    setEdits({ ...draft, ...patch })
  }

  function changeTarget(key: number, patch: DeliveryTarget) {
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
    if (disabled || unavailableLocation) return
    const firstError = Object.keys(attempted ? errors : validate(draft))[0]
    if (firstError) {
      setAttempted(true)
      document.getElementById(firstError)?.focus()
      return
    }
    const fields = applicationFields(draft, defaultLocation)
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
      {deploy && locations.isError && <RequestError error={locations.error} retry={locations.refetch} />}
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
                {locations.isPending && <p role="status">正在加载部署区域…</p>}
                {locations.isSuccess && !defaultLocation && <p role="status">暂无可用的部署区域。</p>}
                {draft.targets.map((target, index) => {
                  const id = `target-${target.key}`
                  const location = target.location || defaultLocation
                  return (
                    <fieldset key={target.key} className={cn("min-w-0 space-y-4", index > 0 && "border-t pt-4")}>
                      <legend className="sr-only">部署环境 {index + 1}</legend>
                      <div className="grid gap-4 sm:grid-cols-2">
                        <FormField id={`${id}-env`} label="环境名称" required maxLength={32}
                          value={target.environment} error={errors[`${id}-env`]}
                          onChange={(environment) => changeTarget(target.key, { environment })} />
                        <FormSelect id={`${id}-location`} label="部署区域" value={location} options={locationOptions}
                          disabled={disabled || !defaultLocation} error={errors[`${id}-location`]}
                          onChange={(location) => changeTarget(target.key, { location })} />
                      </div>
                      {repository(target.key, target.connRef)}
                      <div className="grid gap-4 sm:grid-cols-2">
                        <FormField id={`${id}-path`} label="清单目录" required placeholder="例如 deploy/overlays/dev"
                          maxLength={512} value={target.path} error={errors[`${id}-path`]}
                          onChange={(path) => changeTarget(target.key, { path })} />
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
          <Button type="submit" disabled={disabled || unavailableLocation || (!!application && !edits)}>
            {submitting ? "正在提交…" : application ? "保存设置" : "创建应用"}
          </Button>
        </div>
      </form>
      {application && writer.writable && (
        <section className="flex max-w-4xl flex-wrap items-center justify-between gap-4 border-t pt-5">
          <div className="space-y-1">
            <h2 className="text-lg font-semibold">删除应用</h2>
            <p className="text-[13px] text-muted-foreground">解除仓库和部署关联，不删除共享的仓库连接。</p>
          </div>
          <Button type="button" variant="destructive" disabled={submitting || !application.etag}
            onClick={() => setDeleting(application)}>
            <Trash2 aria-hidden />删除应用
          </Button>
        </section>
      )}
      {connecting !== null && (
        <RepoConnFormDialog projectId={projectId} open
          onCreated={(conn) => selectRepo(connecting, extractRepoConnId(conn.name))}
          onOpenChange={(open) => {
            if (!open) {
              setConnecting(null)
              requestAnimationFrame(() => document.getElementById(repoFieldId(connecting))?.focus())
            }
          }} />
      )}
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
