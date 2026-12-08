import { Check, Copy, Monitor, Moon, Sun } from "lucide-react"
import { useCallback, useState, type ReactNode } from "react"

import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  extractInitial,
  normalizeSafeAvatarUrl,
} from "@/lib/resource-names"
import { useTheme, type ThemeMode } from "@/lib/theme"
import { cn } from "@/lib/utils"

export interface ConsoleBrandMarkProps {
  compact?: boolean
  className?: string
}

/**
 * Global swappable brand mark for Plateau Cloud Console.
 * Renders a geometric plateau contour glyph paired with the Plateau Cloud wordmark.
 */
export function ConsoleBrandMark({
  compact = false,
  className,
}: ConsoleBrandMarkProps) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-2.5 select-none text-foreground",
        className
      )}
    >
      <span
        aria-hidden="true"
        className="inline-flex size-6 shrink-0 items-center justify-center rounded-md bg-primary text-primary-foreground"
      >
        <svg
          viewBox="0 0 20 20"
          fill="none"
          className="size-3.5"
          xmlns="http://www.w3.org/2000/svg"
        >
          <path
            d="M3 14.5L6.5 7.5H13.5L17 14.5H3Z"
            stroke="currentColor"
            strokeWidth="1.75"
            strokeLinejoin="round"
          />
          <path
            d="M6.2 11.2H13.8"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
          />
        </svg>
      </span>
      {!compact && (
        <span className="text-[15px] font-semibold tracking-[-0.02em]">
          Plateau Cloud
        </span>
      )}
    </span>
  )
}

export interface SafeUserAvatarProps {
  src?: string | null
  name?: string | null
  size?: "sm" | "md"
  className?: string
}

export function SafeUserAvatar({
  src,
  name,
  size = "sm",
  className,
}: SafeUserAvatarProps) {
  const [failedSrc, setFailedSrc] = useState<string | null>(null)
  const validUrl = normalizeSafeAvatarUrl(src)
  const showImage = Boolean(validUrl && failedSrc !== validUrl)
  const initial = extractInitial(name, "P")

  return (
    <span
      aria-hidden="true"
      className={cn(
        "inline-flex shrink-0 items-center justify-center overflow-hidden rounded-md border border-border bg-muted font-medium text-foreground select-none",
        size === "sm" ? "size-7 text-[13px]" : "size-9 text-[14px]",
        className
      )}
    >
      {showImage && validUrl ? (
        <img
          src={validUrl}
          alt=""
          referrerPolicy="no-referrer"
          decoding="async"
          onError={() => setFailedSrc(validUrl)}
          className="size-full object-cover"
        />
      ) : (
        <span>{initial}</span>
      )}
    </span>
  )
}

export type SemanticStatusTone = "success" | "warning" | "danger" | "neutral"

export function StatusIndicator({
  tone,
  label,
}: {
  tone: SemanticStatusTone
  label: string
}) {
  const styles: Record<SemanticStatusTone, string> = {
    success: "bg-status-success-bg text-status-success",
    warning: "bg-status-warning-bg text-status-warning",
    danger: "bg-status-danger-bg text-status-danger",
    neutral: "bg-muted text-muted-foreground",
  }
  const dotStyles: Record<SemanticStatusTone, string> = {
    success: "bg-status-success",
    warning: "bg-status-warning",
    danger: "bg-status-danger",
    neutral: "bg-muted-foreground",
  }

  return (
    <span
      className={cn(
        "inline-flex items-center gap-1.5 rounded-sm px-2 py-0.5 text-[13px] font-medium",
        styles[tone]
      )}
    >
      <span
        aria-hidden="true"
        className={cn("size-1.5 rounded-full", dotStyles[tone])}
      />
      <span>{label}</span>
    </span>
  )
}

export function CopyableCode({
  value,
  displayValue,
  className,
}: {
  value: string
  displayValue?: string
  className?: string
}) {
  const [copied, setCopied] = useState(false)

  const handleCopy = useCallback(async () => {
    if (!value) return
    try {
      await navigator.clipboard.writeText(value)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1600)
    } catch {
      // Ignore clipboard permission errors.
    }
  }, [value])

  return (
    <button
      type="button"
      onClick={() => void handleCopy()}
      title="点击复制"
      className={cn(
        "group inline-flex max-w-full items-center gap-1.5 rounded-sm bg-muted px-2 py-0.5 font-mono text-[13px] text-foreground transition-colors duration-150 ease-out hover:bg-border/70 focus-visible:ring-2 focus-visible:ring-ring",
        className
      )}
    >
      <span className="truncate">{displayValue ?? value}</span>
      {copied ? (
        <Check
          className="size-3.5 shrink-0 text-status-success"
          aria-hidden="true"
        />
      ) : (
        <Copy
          className="size-3.5 shrink-0 text-muted-foreground transition-colors duration-150 ease-out group-hover:text-foreground"
          aria-hidden="true"
        />
      )}
    </button>
  )
}

export function PageHeader({
  title,
  description,
  action,
}: {
  title: string
  description?: string
  action?: ReactNode
}) {
  return (
    <header className="flex flex-col gap-3 border-b border-border pb-5 sm:flex-row sm:items-start sm:justify-between">
      <div className="min-w-0 space-y-1">
        <h1 className="text-[24px] leading-[1.25] font-semibold tracking-[-0.025em] text-foreground">
          {title}
        </h1>
        {description && (
          <p className="max-w-[65ch] text-[14px] text-muted-foreground">
            {description}
          </p>
        )}
      </div>
      {action && <div className="shrink-0">{action}</div>}
    </header>
  )
}

const THEME_OPTIONS: ReadonlyArray<{
  value: ThemeMode
  label: string
  icon: typeof Sun
}> = [
  { value: "light", label: "亮色（Latte）", icon: Sun },
  { value: "dark", label: "暗色（Mocha）", icon: Moon },
  { value: "system", label: "跟随浏览器", icon: Monitor },
]

export function ThemeModeMenu() {
  const { mode, setMode } = useTheme()
  const ActiveIcon =
    mode === "system" ? Monitor : mode === "dark" ? Moon : Sun

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label="切换外观模式"
        >
          <ActiveIcon className="size-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-44">
        {THEME_OPTIONS.map((opt) => {
          const Icon = opt.icon
          const selected = mode === opt.value
          return (
            <DropdownMenuItem
              key={opt.value}
              onSelect={() => setMode(opt.value)}
              className="flex items-center gap-2"
            >
              <Icon className="size-4 text-muted-foreground" />
              <span>{opt.label}</span>
              {selected && (
                <Check className="ml-auto size-3.5 shrink-0 text-brand" />
              )}
            </DropdownMenuItem>
          )
        })}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
