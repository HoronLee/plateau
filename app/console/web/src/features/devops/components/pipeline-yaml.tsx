import { Copy, ExternalLink } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { toRepoWebUrl } from "../model"

export function PipelineYaml({ content, url, linkLabel }: {
  content?: string
  url?: string
  linkLabel: string
}) {
  const href = toRepoWebUrl(url)
  async function copy() {
    if (!content) return
    try {
      await navigator.clipboard.writeText(content)
      toast.success("已复制 YAML")
    } catch {
      toast.error("复制失败，请手动复制。")
    }
  }

  return (
    <div className="min-w-0 space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="outline" disabled={!content} onClick={copy}><Copy />复制 YAML</Button>
        {href && (
          <Button asChild variant="outline">
            <a href={href} target="_blank" rel="noopener noreferrer">{linkLabel}<ExternalLink /></a>
          </Button>
        )}
      </div>
      {content ? (
        <pre tabIndex={0} className="max-h-[50dvh] overflow-auto rounded-md border border-border bg-muted/40 p-3 font-mono text-[13px] leading-relaxed">
          <code>{content}</code>
        </pre>
      ) : <p className="text-sm text-muted-foreground">文件内容为空。</p>}
    </div>
  )
}
