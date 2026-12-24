import type { Pipeline, PipelineTrigger } from "@plateau/api/plateau/devops/v1"
import { Files, GitBranch } from "lucide-react"
import { useState, type ReactNode } from "react"

import { Button } from "@/components/ui/button"
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet"
import { PipelineYamlDialog } from "./pipeline-yaml-dialog"

const triggerLabels = [
  ["events", "事件"],
  ["targetBranches", "目标分支"],
  ["pathChanges", "路径"],
  ["pathChangeIgnores", "忽略路径"],
  ["celExpression", "CEL"],
  ["comment", "评论"],
] satisfies [keyof PipelineTrigger, string][]

function TriggerConditions({ trigger }: { trigger: PipelineTrigger }) {
  return (
    <dl className="space-y-1.5 text-[13px]">
      {triggerLabels.map(([key, label]) => {
        const rule = trigger[key]
        if (!rule?.length) return null
        const values = typeof rule === "string" ? [rule] : rule
        return (
          <div key={key} className="flex items-baseline gap-2">
            <dt className="w-14 shrink-0 text-muted-foreground">{label}</dt>
            <dd className="flex min-w-0 flex-wrap gap-1">
              {values.map((value, index) => (
                <code key={index} className="rounded-sm bg-muted px-1.5 py-0.5 wrap-anywhere whitespace-pre-wrap">{value}</code>
              ))}
            </dd>
          </div>
        )
      })}
    </dl>
  )
}

export function PipelineDefinitions({ pipelines, refName, children }: {
  pipelines: readonly Pipeline[]
  refName?: string
  children?: ReactNode
}) {
  const [open, setOpen] = useState(false)
  const errorCount = pipelines.reduce((count, item) => item.parseError ? count + 1 : count, 0)

  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger asChild>
        <Button variant="outline" className="sm:ml-auto">
          <Files />查看定义
          {errorCount > 0 && (
            <span className="rounded-sm bg-status-danger-bg px-1.5 text-[13px] text-status-danger">
              {errorCount} 个解析错误
            </span>
          )}
        </Button>
      </SheetTrigger>
      {open && (
        <SheetContent className="gap-0 data-[side=right]:w-full sm:max-w-xl">
          <SheetHeader className="border-b border-border pr-12">
            <SheetTitle>流水线定义</SheetTitle>
            <SheetDescription className="flex items-center gap-1.5 text-[13px] wrap-anywhere">
              <GitBranch className="size-4 shrink-0" />{refName || "默认分支"}
            </SheetDescription>
          </SheetHeader>
          <div className="min-h-0 overflow-y-auto px-4 pb-4">
            {children && <div className="pt-4">{children}</div>}
            {pipelines.length === 0 && !children && (
              <p className="py-6 text-center text-muted-foreground">当前引用下没有匹配的流水线定义。</p>
            )}
            <ul className="divide-y divide-border">
              {pipelines.map((item) => (
                <li key={item.name} className="space-y-3 py-4 wrap-anywhere">
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <h3 className="font-semibold">{item.pipelineName || item.pipelineId}</h3>
                        {item.sharedAcrossRepo && (
                          <span className="rounded-sm bg-muted px-1.5 py-0.5 text-[13px] text-muted-foreground">仓库共享</span>
                        )}
                      </div>
                      <p className="font-mono text-[13px] text-muted-foreground">{item.filePath}</p>
                    </div>
                    {item.name && <PipelineYamlDialog pipelineName={item.name} refName={item.ref || refName} />}
                  </div>
                  {item.trigger && <TriggerConditions trigger={item.trigger} />}
                  {item.parseError && (
                    <p className="rounded-md bg-status-danger-bg px-3 py-2 text-[13px] text-status-danger">
                      解析错误：{item.parseError}
                    </p>
                  )}
                </li>
              ))}
            </ul>
          </div>
        </SheetContent>
      )}
    </Sheet>
  )
}
