"use client"

import { SiGithub, SiGoogle } from "@icons-pack/react-simple-icons"
import type { ExternalIdentityProvider } from "@plateau/api/plateau/iam/authn/v1"
import { LoaderCircle } from "lucide-react"

import { AppLogo } from "@/components/app-logo"
import { Button } from "@/components/ui/button"
import { resolveIdpDisplayName, type IdpDisplaySource } from "@/lib/idp"
import { normalizeHttpImageUrl } from "@/lib/oidc-display"
import { cn } from "@/lib/utils"

type IdpIconSize = "button" | "sm" | "md"

const containerSizeClasses: Record<Exclude<IdpIconSize, "button">, string> = {
  sm: "size-9 rounded-xl",
  md: "size-11 rounded-2xl",
}

export interface IdpIconProps {
  provider: IdpDisplaySource
  size?: IdpIconSize
  className?: string
}

export function IdpIcon({
  provider,
  size = "button",
  className,
}: IdpIconProps) {
  const displayName = resolveIdpDisplayName(provider)
  const hasCustomLogo = Boolean(normalizeHttpImageUrl(provider.logoUri))

  if (!hasCustomLogo) {
    if (provider.template === "IDENTITY_PROVIDER_TEMPLATE_GOOGLE") {
      if (size === "button") {
        return (
          <SiGoogle
            color="default"
            size={18}
            aria-hidden="true"
            className={cn("shrink-0", className)}
          />
        )
      }
      return (
        <span
          aria-hidden="true"
          className={cn(
            "inline-flex shrink-0 items-center justify-center bg-background ring-1 ring-border/80",
            containerSizeClasses[size],
            className
          )}
        >
          <SiGoogle
            color="default"
            size={size === "md" ? 20 : 18}
            aria-hidden="true"
          />
        </span>
      )
    }

    if (provider.template === "IDENTITY_PROVIDER_TEMPLATE_GITHUB") {
      if (size === "button") {
        return (
          <SiGithub
            size={18}
            aria-hidden="true"
            className={cn("shrink-0 text-foreground", className)}
          />
        )
      }
      return (
        <span
          aria-hidden="true"
          className={cn(
            "inline-flex shrink-0 items-center justify-center bg-background text-foreground ring-1 ring-border/80",
            containerSizeClasses[size],
            className
          )}
        >
          <SiGithub size={size === "md" ? 20 : 18} aria-hidden="true" />
        </span>
      )
    }
  }

  if (size === "button") {
    return (
      <AppLogo
        src={provider.logoUri}
        name={displayName}
        size="xs"
        className={cn("size-5 rounded-md text-[11px]", className)}
      />
    )
  }

  return (
    <AppLogo
      src={provider.logoUri}
      name={displayName}
      size={size}
      className={className}
    />
  )
}

export interface IdpButtonGroupProps {
  providers: readonly ExternalIdentityProvider[]
  action: "login" | "register"
  dividerText: string
  disabled?: boolean
  loadingIdpId?: string | null
  onSelect(provider: ExternalIdentityProvider): void
}

export function IdpButtonGroup({
  providers,
  action,
  dividerText,
  disabled = false,
  loadingIdpId = null,
  onSelect,
}: IdpButtonGroupProps) {
  const validProviders = providers.filter((item) => Boolean(item.idpId?.trim()))
  if (validProviders.length === 0) {
    return null
  }

  return (
    <div className="mb-5 grid gap-5">
      <div className="grid gap-2.5">
        {validProviders.map((provider) => {
          const idpId = provider.idpId!.trim()
          const displayName = resolveIdpDisplayName(provider)
          const isLoading = loadingIdpId === idpId
          const label =
            action === "register"
              ? `使用 ${displayName} 注册`
              : `使用 ${displayName} 继续`

          return (
            <Button
              key={idpId}
              type="button"
              variant="outline"
              size="lg"
              className="h-10 w-full gap-2.5 font-medium"
              disabled={disabled || isLoading}
              onClick={() => onSelect(provider)}
            >
              {isLoading ? (
                <LoaderCircle
                  className="size-4 animate-spin"
                  aria-hidden="true"
                />
              ) : (
                <IdpIcon provider={provider} size="button" />
              )}
              <span className="truncate">{label}</span>
            </Button>
          )
        })}
      </div>

      <div className="relative flex items-center py-0.5" role="separator">
        <div className="grow border-t border-border" />
        <span className="mx-3 shrink-0 text-xs text-muted-foreground">
          {dividerText}
        </span>
        <div className="grow border-t border-border" />
      </div>
    </div>
  )
}
