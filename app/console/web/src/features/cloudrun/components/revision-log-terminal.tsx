import { useEffect, useState } from "react"
import type { Revision } from "@plateau/api/plateau/cloudrun/v1"
import { RefreshCw } from "lucide-react"

import { Button } from "@/components/ui/button"
import type * as TerminalModule from "./log-terminal-view"

export default function RevisionLogTerminal({ revision }: { revision: Revision }) {
  const [view, setView] = useState<typeof TerminalModule | "failed">()

  useEffect(() => {
    if (view) return
    let cancelled = false
    void import("./log-terminal-view").then(
      (module) => { if (!cancelled) setView(module) },
      () => { if (!cancelled) setView("failed") }
    )
    return () => { cancelled = true }
  }, [view])

  if (view === "failed") {
    return (
      <div role="alert" className="flex items-center gap-2 text-status-danger">
        日志终端加载失败。
        <Button variant="outline" onClick={() => setView(undefined)}><RefreshCw />重试</Button>
      </div>
    )
  }
  if (!view) return <p role="status">正在加载日志终端…</p>
  return <view.LogTerminalView key={revision.uid ?? revision.name} revision={revision} />
}
