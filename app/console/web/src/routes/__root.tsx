import { createRootRoute, Link, Outlet } from "@tanstack/react-router"

import { Button } from "@/components/ui/button"

export const Route = createRootRoute({
  component: () => <Outlet />,
  notFoundComponent: () => (
    <div className="flex min-h-dvh flex-col items-center justify-center bg-background px-4 text-center">
      <div className="max-w-md space-y-4">
        <h1 className="text-[24px] font-semibold tracking-[-0.025em] text-foreground">
          未找到请求的控制台页面
        </h1>
        <p className="text-[14px] text-muted-foreground">
          该资源路径可能已变更或不存在，请返回控制台主页重新选择组织或项目。
        </p>
        <Button asChild>
          <Link to="/">返回控制台主页</Link>
        </Button>
      </div>
    </div>
  ),
})
