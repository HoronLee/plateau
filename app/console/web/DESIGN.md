---
version: alpha
name: Geist Precision
description: High-density cloud infrastructure console design system blending crisp 1px monochrome structure with purposeful engineering blue accents across light and dark modes.
colors:
  canvas: "#FAFAFA"
  surface: "#FFFFFF"
  surface-subtle: "#F4F4F5"
  border: "#E5E5E5"
  border-strong: "#D4D4D4"
  text-primary: "#171717"
  text-muted: "#525252"
  primary: "#171717"
  on-primary: "#FFFFFF"
  accent: "#005FCC"
  success: "#15803D"
  success-subtle: "#F0FDF4"
  warning: "#B45309"
  warning-subtle: "#FFFBEB"
  danger: "#B91C1C"
  danger-subtle: "#FEF2F2"
  danger-solid: "#DC2626"
  dark-canvas: "#0A0A0A"
  dark-surface: "#111111"
  dark-surface-subtle: "#1A1A1A"
  dark-border: "#262626"
  dark-border-strong: "#404040"
  dark-text-primary: "#EDEDED"
  dark-text-muted: "#A1A1A1"
  dark-primary: "#EDEDED"
  dark-on-primary: "#0A0A0A"
  dark-accent: "#52A8FF"
  dark-success: "#4ADE80"
  dark-success-subtle: "#0D2818"
  dark-warning: "#FBBF24"
  dark-warning-subtle: "#291D09"
  dark-danger: "#F87171"
  dark-danger-subtle: "#2A1215"
typography:
  headline-lg:
    fontFamily: "Geist Sans, -apple-system, BlinkMacSystemFont, PingFang SC, Microsoft YaHei, sans-serif"
    fontSize: 1.5rem
    fontWeight: 600
    lineHeight: 1.25
    letterSpacing: -0.025em
  headline-md:
    fontFamily: "Geist Sans, -apple-system, BlinkMacSystemFont, PingFang SC, Microsoft YaHei, sans-serif"
    fontSize: 1.125rem
    fontWeight: 600
    lineHeight: 1.35
    letterSpacing: -0.015em
  body-md:
    fontFamily: "Geist Sans, -apple-system, BlinkMacSystemFont, PingFang SC, Microsoft YaHei, sans-serif"
    fontSize: 0.875rem
    fontWeight: 400
    lineHeight: 1.5
    fontFeature: '"tnum" 1'
  label-md:
    fontFamily: "Geist Sans, -apple-system, BlinkMacSystemFont, PingFang SC, Microsoft YaHei, sans-serif"
    fontSize: 0.875rem
    fontWeight: 500
    lineHeight: 1.4
    fontFeature: '"tnum" 1'
  caption-sm:
    fontFamily: "Geist Sans, -apple-system, BlinkMacSystemFont, PingFang SC, Microsoft YaHei, sans-serif"
    fontSize: 0.8125rem
    fontWeight: 400
    lineHeight: 1.4
    fontFeature: '"tnum" 1'
  code-sm:
    fontFamily: "Geist Mono, JetBrains Mono, ui-monospace, SFMono-Regular, Menlo, monospace"
    fontSize: 0.8125rem
    fontWeight: 400
    lineHeight: 1.45
rounded:
  none: 0px
  sm: 4px
  md: 6px
  lg: 8px
spacing:
  space-1: 4px
  space-2: 8px
  space-3: 12px
  space-4: 16px
  space-6: 24px
  space-8: 32px
  topbar: 48px
  sidebar: 224px
  sidebar-collapsed: 56px
components:
  app-canvas:
    backgroundColor: "{colors.canvas}"
    textColor: "{colors.text-primary}"
  app-canvas-dark:
    backgroundColor: "{colors.dark-canvas}"
    textColor: "{colors.dark-text-primary}"
  panel-surface:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text-primary}"
    rounded: "{rounded.lg}"
    padding: 16px
  panel-surface-dark:
    backgroundColor: "{colors.dark-surface}"
    textColor: "{colors.dark-text-primary}"
    rounded: "{rounded.lg}"
    padding: 16px
  table-header:
    backgroundColor: "{colors.surface-subtle}"
    textColor: "{colors.text-muted}"
    typography: "{typography.caption-sm}"
    padding: 10px
  table-header-dark:
    backgroundColor: "{colors.dark-surface-subtle}"
    textColor: "{colors.dark-text-muted}"
    typography: "{typography.caption-sm}"
    padding: 10px
  divider-rule:
    backgroundColor: "{colors.border}"
    height: 1px
  divider-rule-strong:
    backgroundColor: "{colors.border-strong}"
    height: 1px
  divider-rule-dark:
    backgroundColor: "{colors.dark-border}"
    height: 1px
  divider-rule-strong-dark:
    backgroundColor: "{colors.dark-border-strong}"
    height: 1px
  button-primary:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    typography: "{typography.label-md}"
    rounded: "{rounded.md}"
    height: 34px
    padding: 12px
  button-primary-dark:
    backgroundColor: "{colors.dark-primary}"
    textColor: "{colors.dark-on-primary}"
    typography: "{typography.label-md}"
    rounded: "{rounded.md}"
    height: 34px
    padding: 12px
  button-danger:
    backgroundColor: "{colors.danger-solid}"
    textColor: "{colors.on-primary}"
    typography: "{typography.label-md}"
    rounded: "{rounded.md}"
    height: 34px
    padding: 12px
  nav-link-active:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.accent}"
    typography: "{typography.label-md}"
    rounded: "{rounded.md}"
    height: 32px
  nav-link-active-dark:
    backgroundColor: "{colors.dark-surface}"
    textColor: "{colors.dark-accent}"
    typography: "{typography.label-md}"
    rounded: "{rounded.md}"
    height: 32px
  badge-success:
    backgroundColor: "{colors.success-subtle}"
    textColor: "{colors.success}"
    typography: "{typography.caption-sm}"
    rounded: "{rounded.sm}"
    padding: 6px
  badge-success-dark:
    backgroundColor: "{colors.dark-success-subtle}"
    textColor: "{colors.dark-success}"
    typography: "{typography.caption-sm}"
    rounded: "{rounded.sm}"
    padding: 6px
  banner-warning:
    backgroundColor: "{colors.warning-subtle}"
    textColor: "{colors.warning}"
    typography: "{typography.body-md}"
    rounded: "{rounded.md}"
    padding: 12px
  banner-warning-dark:
    backgroundColor: "{colors.dark-warning-subtle}"
    textColor: "{colors.dark-warning}"
    typography: "{typography.body-md}"
    rounded: "{rounded.md}"
    padding: 12px
  banner-danger:
    backgroundColor: "{colors.danger-subtle}"
    textColor: "{colors.danger}"
    typography: "{typography.body-md}"
    rounded: "{rounded.md}"
    padding: 12px
  banner-danger-dark:
    backgroundColor: "{colors.dark-danger-subtle}"
    textColor: "{colors.dark-danger}"
    typography: "{typography.body-md}"
    rounded: "{rounded.md}"
    padding: 12px
---

# Plateau Cloud Console Design System

## Overview

Geist Precision is an engineering-first visual system crafted for **Plateau Cloud Console**. Drawing inspiration from Vercel Geist's razor-sharp monochrome structure and Cloudflare Dashboard's operational clarity, the interface prioritizes scannable hierarchy, crisp `1px` rules, compact controls, and zero decorative clutter.

Every view opens directly into the live workspace without marketing banners or ornamental illustrations. Hierarchy comes from deliberate contrast, tabular alignment, and surface separation rather than heavy drop shadows or nested card cages.

## Colors

The color system pairs a neutral architectural canvas with high-contrast ink actions and a single purposeful engineering blue accent across both Light and Dark themes.

- **Canvas (`#FAFAFA` / `#0A0A0A`):** Subtle off-white and deep obsidian backdrop beneath workspace surfaces.
- **Surface (`#FFFFFF` / `#111111`):** Clean primary workspace tables, sidebars, topbar, modals, and drawers.
- **Surface Subtle (`#F4F4F5` / `#1A1A1A`):** Table headers, hover rows, command palette highlights, and inline code blocks.
- **Borders (`#E5E5E5` & `#D4D4D4` / `#262626` & `#404040`):** Crisp `1px` structural hairlines and input hover boundaries.
- **Primary Action (`#171717` on `#FFFFFF` / `#EDEDED` on `#0A0A0A`):** High-contrast monochrome primary CTA buttons.
- **Engineering Accent (`#005FCC` / `#52A8FF`):** Reserved strictly for active navigation indicators, interactive links, and keyboard focus rings.
- **Semantic States:** WCAG AA verified pairs for active status (`success`), frozen/expiring alerts (`warning`), and destructive revocation (`danger`).

## Typography

Strictly two font families are used across the entire console:

- **Interface & Prose (`Geist Sans` with system CJK fallbacks):** Carries headings, navigation, form controls, and table cells with `tabular-nums` enabled so counts, timestamps, and quotas align vertically.
- **Technical Identifiers (`Geist Mono` / `JetBrains Mono`):** Reserved exclusively for canonical resource names (`projects/...`), `sa_` OAuth client IDs, secret prefixes, and CLI snippets.

Body views lock to four disciplined console steps (`24px` page title, `18px` section/dialog heading, `14px` standard control/table text, `13px` secondary metadata and monospace identifiers). Never render `< 13px` text above the fold or tracked-out `ALL CAPS` eyebrow kickers.

## Layout

The console shell uses a fixed `48px` global context topbar (`<ConsoleBrandMark /> / [Organization] / [Project]`, `⌘K` command trigger, theme toggle, user menu) above a single-column collapsible sidebar (`224px` expanded, `56px` icon rail collapsed) and a fluid workspace canvas (`max-width: 1360px` centered with `24px–32px` horizontal padding).

## Elevation & Depth

Depth is expressed through `1px` structural borders and tonal surface contrast (`canvas` vs `surface` vs `surface-subtle`) instead of diffuse card shadows. Floating overlays (dropdowns, command palette, dialogs, drawers) use a crisp `1px` border paired with a subtle ambient shadow.

## Shapes

Controls, inputs, buttons, and menu items use a sharp `6px` (`rounded.md`) corner radius; panels, tables, dialogs, and drawers use `8px` (`rounded.lg`). Pill capsules (`9999px`) are avoided on buttons and navigation bars.

## Components

- **Buttons:** Primary actions use solid monochrome contrast (`34px` default height); secondary actions use `1px` bordered `surface` buttons; destructive confirmations use `danger-solid`.
- **Tables:** Single outer `1px` border on `surface` with `surface-subtle` header row, `1px` row dividers, and right-aligned row action menus—never wrap a bordered table inside another bordered card.
- **Forms & Drawers:** Explicit sentence-case labels, inline validation messages, and one-time secret modals that purge sensitive plaintext on close.

## Do's and Don'ts

- Do open every route directly with the `<h1>` page title, concise description, and at most one primary CTA button in the header row.
- Don't nest bordered cards inside bordered cards; separate sections with whitespace and `1px` horizontal dividers.
- Do render resource IDs, `oauth2_client_id`, and `secret_prefix` in `Geist Mono` with one-click copy feedback.
- Don't use decorative non-interactive badges, `ALL CAPS` micro-kickers, or unprompted marketing hero banners.
- Do respect `@media (prefers-reduced-motion: reduce)` and scope CSS transitions to explicit `opacity`, `transform`, and `color` properties (`150ms–200ms` ease-out).
