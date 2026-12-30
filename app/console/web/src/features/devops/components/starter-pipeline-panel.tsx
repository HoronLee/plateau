import type { StarterPipelinePreset } from "@plateau/api/plateau/devops/v1"
import { FileCode2 } from "lucide-react"
import { useState } from "react"

import { CopyableCode } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { RequestError } from "@/features/cloudrun/components/status-badges"
import { useStarterPipeline } from "../api"
import { PipelineYaml } from "./pipeline-yaml"

interface StarterProps {
  projectId: string
  applicationId: string
}

const mainBuild = "STARTER_PIPELINE_PRESET_MAIN_BUILD_PUSH"
const pullRequest = "STARTER_PIPELINE_PRESET_PULL_REQUEST_CHECK"

export function StarterPipelinePanel({ projectId, applicationId }: StarterProps) {
  const [preset, setPreset] = useState<StarterPipelinePreset>(mainBuild)
  const query = useStarterPipeline(projectId, applicationId, preset)

  return (
    <div className="min-w-0 space-y-3">
      <Tabs value={preset} onValueChange={(value) => {
        if (value === mainBuild || value === pullRequest) setPreset(value)
      }}>
        <TabsList aria-label="起步示例">
          <TabsTrigger value={mainBuild}>主分支构建推送</TabsTrigger>
          <TabsTrigger value={pullRequest}>PR 检查</TabsTrigger>
        </TabsList>
      </Tabs>
      {query.isPending ? (
        <p role="status" className="py-6 text-center text-sm text-muted-foreground">正在生成起步 YAML…</p>
      ) : query.isError ? (
        <RequestError error={query.error} retry={query.refetch} />
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-2 text-[13px] wrap-anywhere text-muted-foreground">
            {query.data.filePath && <>提交路径<CopyableCode value={query.data.filePath} /></>}
            {query.data.defaultBranch && <span>默认分支 {query.data.defaultBranch}</span>}
          </div>
          <PipelineYaml content={query.data.rawYaml} url={query.data.repoWebUrl} linkLabel="前往仓库" />
        </>
      )}
    </div>
  )
}

export function StarterPipelineDialog({ projectId, applicationId }: StarterProps) {
  const [open, setOpen] = useState(false)
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button variant="outline"><FileCode2 />起步示例</Button>
      </DialogTrigger>
      {open && (
        <DialogContent className="max-h-[90dvh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>流水线起步示例</DialogTitle>
            <DialogDescription className="wrap-anywhere">
              请确认 {applicationId} 的源码仓库已配置 Webhook，再将示例提交到仓库。
            </DialogDescription>
          </DialogHeader>
          <StarterPipelinePanel projectId={projectId} applicationId={applicationId} />
        </DialogContent>
      )}
    </Dialog>
  )
}
