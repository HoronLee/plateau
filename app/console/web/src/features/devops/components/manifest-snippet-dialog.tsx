import { Check, Copy } from "lucide-react"
import { useMemo, useState } from "react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { buildStandardManifestSnippet } from "../deployment-status"
import { YamlCodeBlock } from "./pipeline-yaml"

export function ManifestSnippetDialog({
  open,
  onOpenChange,
  applicationId,
  artifactRepo,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  applicationId?: string
  artifactRepo?: string
}) {
  const [copied, setCopied] = useState(false)
  const yaml = useMemo(
    () => buildStandardManifestSnippet({ applicationId, artifactRepo }),
    [applicationId, artifactRepo]
  )

  async function handleCopy() {
    try {
      await navigator.clipboard.writeText(yaml)
      setCopied(true)
      toast.success("已复制清单示例")
      window.setTimeout(() => setCopied(false), 1600)
    } catch {
      toast.error("复制失败，请手动复制。")
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>清单示例</DialogTitle>
          <DialogDescription>
            将以下标准 Deployment + Service 清单保存至部署仓库目录，无需声明 namespace。
          </DialogDescription>
        </DialogHeader>
        <YamlCodeBlock content={yaml} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            关闭
          </Button>
          <Button type="button" onClick={() => void handleCopy()}>
            {copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
            {copied ? "已复制" : "复制 YAML"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
