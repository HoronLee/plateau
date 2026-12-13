import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { RouterProvider } from "@tanstack/react-router"
import { CircleCheck, CircleX, Info, TriangleAlert } from "lucide-react"
import { StrictMode, type CSSProperties } from "react"
import { createRoot } from "react-dom/client"
import { Toaster } from "sonner"

import { TooltipProvider } from "@/components/ui/tooltip"
import { ThemeProvider, useTheme } from "@/lib/theme"
import { router } from "@/router"
import "@/styles/globals.css"

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      refetchOnWindowFocus: false,
      retry: 0,
    },
  },
})

function ThemedToaster() {
  const { resolvedTheme } = useTheme()
  return (
    <Toaster
      theme={resolvedTheme}
      position="bottom-right"
      richColors={false}
      style={{
        "--normal-bg": "var(--popover)",
        "--normal-text": "var(--popover-foreground)",
        "--normal-border": "var(--border)",
      } as CSSProperties}
      icons={{
        success: <CircleCheck className="size-4 text-status-success" />,
        info: <Info className="size-4 text-brand" />,
        warning: <TriangleAlert className="size-4 text-status-warning" />,
        error: <CircleX className="size-4 text-status-danger" />,
      }}
    />
  )
}

const rootElement = document.getElementById("root")
if (!rootElement) {
  throw new Error("Root container #root was not found")
}

createRoot(rootElement).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <ThemeProvider>
        <TooltipProvider delayDuration={200}>
          <RouterProvider router={router} />
          <ThemedToaster />
        </TooltipProvider>
      </ThemeProvider>
    </QueryClientProvider>
  </StrictMode>
)
