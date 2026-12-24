import { FileCode2, GitCommitHorizontal } from "lucide-react"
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
import { RequestError } from "@/features/cloudrun/components/status-badges"
import { usePipeline } from "../api"
import { PipelineYaml } from "./pipeline-yaml"

interface PipelineFile {
  pipelineName: string
  refName?: string
}

export function PipelineYamlDialog({ pipelineName, refName }: PipelineFile) {
  const [open, setOpen] = useState(false)
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button variant="outline"><FileCode2 />查看 YAML</Button>
      </DialogTrigger>
      {open && <PipelineSource pipelineName={pipelineName} refName={refName} />}
    </Dialog>
  )
}

function PipelineSource({ pipelineName, refName }: PipelineFile) {
  const query = usePipeline(pipelineName, refName)
  const pipeline = query.isSuccess ? query.data : undefined
  return (
    <DialogContent className="max-h-[90dvh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-3xl">
      <DialogHeader>
        <DialogTitle className="wrap-anywhere">{pipeline?.pipelineName || "流水线定义"}</DialogTitle>
        <DialogDescription className="font-mono text-[13px] wrap-anywhere">
          {pipeline?.filePath || pipelineName}
          {pipeline?.ref && ` · ${pipeline.ref}`}
        </DialogDescription>
      </DialogHeader>
      {query.isPending && <p role="status" className="py-6 text-center text-muted-foreground">正在读取源文件…</p>}
      {query.isError && <RequestError error={query.error} retry={query.refetch} />}
      {pipeline && (
        <>
          {pipeline.commitSha && (
            <div className="flex flex-wrap items-center gap-2 text-[13px] text-muted-foreground">
              <GitCommitHorizontal className="size-4" />Commit SHA
              <CopyableCode value={pipeline.commitSha} />
            </div>
          )}
          {pipeline.parseError && (
            <p role="alert" className="rounded-md bg-status-danger-bg px-3 py-2 wrap-anywhere text-status-danger">
              {pipeline.parseError}
            </p>
          )}
          <PipelineYaml content={pipeline.rawYaml} url={pipeline.webUrl} linkLabel="查看 Git 原文件" />
        </>
      )}
    </DialogContent>
  )
}
