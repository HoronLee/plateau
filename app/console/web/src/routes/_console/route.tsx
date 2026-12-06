import { createFileRoute, Outlet } from "@tanstack/react-router"

import { ConsoleShell } from "@/components/shell/console-shell"

export const Route = createFileRoute("/_console")({
  component: () => (
    <ConsoleShell>
      <Outlet />
    </ConsoleShell>
  ),
})
