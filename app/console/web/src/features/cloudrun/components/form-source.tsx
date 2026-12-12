import type { RegistryAuth } from "@plateau/api/plateau/cloudrun/v1"
import { Boxes, Braces, GitBranch } from "lucide-react"

import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"
import { FormField, FormSelect } from "./form-fields"

const sources = [
  { label: "从现有容器镜像部署", icon: Boxes, active: true },
  { label: "从代码仓库持续部署", icon: GitBranch, active: false },
  { label: "使用内嵌编辑器创建函数", icon: Braces, active: false },
]

export function FormSource({ image, error, onChange }: {
  image: string
  error?: string
  onChange: (image: string) => void
}) {
  return (
    <div className="space-y-4">
      <fieldset className="grid min-w-0 gap-2 sm:grid-cols-3">
        <legend className="mb-3 text-lg font-semibold">部署来源</legend>
        {sources.map(({ label, icon: Icon, active }) => (
          <label key={label} className={cn(
            "flex min-w-0 items-center gap-2 rounded-lg border p-3 font-medium sm:flex-col sm:items-start",
            active ? "border-primary bg-primary/5 text-brand" : "cursor-not-allowed bg-card text-muted-foreground opacity-60"
          )}>
            <span className="flex items-center gap-3 sm:w-full sm:justify-between">
              <Icon className="size-5" aria-hidden />
              <input type="radio" name="deployment-source" className="accent-primary" disabled={!active} defaultChecked={active} />
            </span>
            {label}
          </label>
        ))}
      </fieldset>
      <div className="flex flex-wrap items-start gap-2">
        <div className="min-w-0 grow basis-64">
          <FormField id="image" label="容器镜像地址" value={image} error={error} required
            className="font-mono" placeholder="registry.example.com/team/app:latest" spellCheck={false}
            autoCapitalize="none" onChange={onChange} />
        </div>
        <Button type="button" variant="outline" className="sm:mt-[22px]"
          onClick={() => onChange("us-docker.pkg.dev/cloudrun/container/hello")}>
          填入示例镜像
        </Button>
      </div>
    </div>
  )
}

export function RegistryFields({ configured, auth, errors, onChange }: {
  configured: boolean
  auth?: RegistryAuth | null
  errors: Record<string, string>
  onChange: (auth?: RegistryAuth | null) => void
}) {
  return (
    <div className="mt-4 grid gap-4 sm:grid-cols-2">
      <FormSelect id="registryMode" label="拉取凭据" value={auth === null ? "clear" : auth ? "replace" : "keep"}
        options={[
          { value: "keep", label: configured ? "保持不变" : "不使用凭据" },
          { value: "replace", label: configured ? "替换新凭据" : "配置拉取凭据" },
          ...(configured ? [{ value: "clear", label: "清除凭据" }] : []),
        ]}
        onChange={(mode) => onChange(mode === "replace" ? {} : mode === "clear" ? null : undefined)} />
      {auth && (
        <>
          <FormField id="registryServer" label="仓库地址" value={auth.server} placeholder="选填" spellCheck={false}
            error={errors.registryServer} onChange={(server) => onChange({ ...auth, server })} />
          <FormField id="registryUsername" label="用户名" required autoComplete="off" value={auth.username}
            error={errors.registryUsername} onChange={(username) => onChange({ ...auth, username })} />
          <FormField id="registryPassword" label="密码" required type="password" autoComplete="new-password"
            value={auth.password} error={errors.registryPassword} onChange={(password) => onChange({ ...auth, password })} />
        </>
      )}
    </div>
  )
}
