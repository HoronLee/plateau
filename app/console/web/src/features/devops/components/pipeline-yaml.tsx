import { Copy, ExternalLink } from "lucide-react"
import { type CSSProperties, useMemo } from "react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"
import { toRepoWebUrl } from "../model"
import { tokenizeYamlLines } from "../yaml-highlight"

export function YamlCodeBlock({
  content,
  className,
}: {
  content: string
  className?: string
}) {
  const lines = useMemo(() => tokenizeYamlLines(content), [content])

  return (
    <pre
      tabIndex={0}
      className={cn(
        "max-h-[52dvh] overflow-auto rounded-md border border-border bg-card py-3 font-mono text-[13px] leading-relaxed",
        className
      )}
    >
      <code className="grid min-w-max">
        {lines.map((line, lineIdx) => (
          <span
            key={lineIdx}
            className="flex px-3 hover:bg-muted/45"
          >
            <span
              aria-hidden="true"
              className="mr-4 inline-block w-7 shrink-0 text-right text-xs leading-relaxed text-muted-foreground/60 select-none"
            >
              {lineIdx + 1}
            </span>
            <span className="min-w-0 flex-1 whitespace-pre">
              {line.length > 0
                ? line.map((span, spanIdx) => (
                    <span
                      key={spanIdx}
                      className="shiki-token"
                      style={span.style as CSSProperties}
                    >
                      {span.content}
                    </span>
                  ))
                : "\n"}
            </span>
          </span>
        ))}
      </code>
    </pre>
  )
}

export function PipelineYaml({
  content,
  url,
  linkLabel,
}: {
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
        <Button variant="outline" disabled={!content} onClick={copy}>
          <Copy />
          复制 YAML
        </Button>
        {href && linkLabel && (
          <Button asChild variant="outline">
            <a href={href} target="_blank" rel="noopener noreferrer">
              {linkLabel}
              <ExternalLink />
            </a>
          </Button>
        )}
      </div>
      {content ? (
        <YamlCodeBlock content={content} />
      ) : (
        <p className="text-sm text-muted-foreground">文件内容为空。</p>
      )}
    </div>
  )
}
