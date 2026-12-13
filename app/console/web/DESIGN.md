---
version: alpha
name: Catppuccin Cloud Console
description: High-density cloud infrastructure console design system pairing Catppuccin Latte (light) and Catppuccin Mocha (dark) tonal surfaces with Catppuccin Blue primary actions and crisp 1px Surface 0 structural hairlines.
colors:
  canvas: "#EFF1F5"
  chrome: "#E6E9EF"
  surface: "color-mix(in srgb, #FFFFFF 55%, #EFF1F5)"
  surface-subtle: "#DCE0E8"
  hairline: "#CCD0DA"
  hairline-strong: "#BCC0CC"
  text-primary: "#4C4F69"
  text-muted: "#5C5F77"
  primary: "#1E66F5"
  brand-primary: "#1E66F5"
  on-primary: "#FFFFFF"
  success: "color-mix(in srgb, #40A02B 65%, #11111B)"
  success-subtle: "color-mix(in srgb, #40A02B 10%, #EFF1F5)"
  warning: "color-mix(in srgb, #DF8E1D 55%, #11111B)"
  warning-subtle: "color-mix(in srgb, #DF8E1D 12%, #EFF1F5)"
  danger: "color-mix(in srgb, #D20F39 85%, #11111B)"
  danger-subtle: "color-mix(in srgb, #D20F39 10%, #EFF1F5)"
  danger-solid: "#D20F39"
  dark-canvas: "#1E1E2E"
  dark-chrome: "#181825"
  dark-surface: "#1E1E2E"
  dark-surface-subtle: "#313244"
  dark-hairline: "#313244"
  dark-hairline-strong: "#45475A"
  dark-text-primary: "#CDD6F4"
  dark-text-muted: "#A6ADC8"
  dark-primary: "#89B4FA"
  dark-on-primary: "#11111B"
  dark-success: "#A6E3A1"
  dark-success-subtle: "color-mix(in srgb, #A6E3A1 12%, #1E1E2E)"
  dark-warning: "#F9E2AF"
  dark-warning-subtle: "color-mix(in srgb, #F9E2AF 12%, #1E1E2E)"
  dark-danger: "#F38BA8"
  dark-danger-subtle: "color-mix(in srgb, #F38BA8 12%, #1E1E2E)"
  dark-danger-solid: "#F38BA8"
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
  shell-chrome:
    backgroundColor: "{colors.chrome}"
    textColor: "{colors.text-primary}"
    height: "{spacing.topbar}"
  shell-chrome-dark:
    backgroundColor: "{colors.dark-chrome}"
    textColor: "{colors.dark-text-primary}"
    height: "{spacing.topbar}"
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
    backgroundColor: "{colors.hairline}"
    height: 1px
  divider-rule-strong:
    backgroundColor: "{colors.hairline-strong}"
    height: 1px
  divider-rule-dark:
    backgroundColor: "{colors.dark-hairline}"
    height: 1px
  divider-rule-strong-dark:
    backgroundColor: "{colors.dark-hairline-strong}"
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
  button-danger-dark:
    backgroundColor: "{colors.dark-danger-solid}"
    textColor: "{colors.dark-on-primary}"
    typography: "{typography.label-md}"
    rounded: "{rounded.md}"
    height: 34px
    padding: 12px
  nav-link-active:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.brand-primary}"
    typography: "{typography.label-md}"
    rounded: "{rounded.md}"
    height: 32px
  nav-link-active-dark:
    backgroundColor: "{colors.dark-surface-subtle}"
    textColor: "{colors.dark-primary}"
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

Catppuccin Cloud Console is an engineering-first visual system crafted for **Plateau Cloud Console**. It combines the soothing, low-fatigue tonal harmony of **Catppuccin Latte** (Light) and **Catppuccin Mocha** (Dark) with crisp `1px` structural rules, tabular typography, compact controls, and zero decorative clutter.

Every view opens directly into the live workspace without marketing banners or ornamental illustrations. Hierarchy comes from Catppuccin's native tonal layering (`Base`, `Mantle`, `Crust`, and `Surface 0`), tabular alignment, and purposeful **Catppuccin Blue** actions rather than heavy drop shadows or nested card cages.

## Colors

The color system adopts the official **Catppuccin Latte** (Light) and **Catppuccin Mocha** (Dark) palettes, pairing calm architectural surfaces with **Catppuccin Blue** primary actions and WCAG AA verified semantic states.

- **Workspace Canvas (`#EFF1F5` Latte Base / `#1E1E2E` Mocha Base):** Primary workspace stage beneath resource views and forms.
- **Shell Chrome (`#E6E9EF` Latte Mantle / `#181825` Mocha Mantle):** Dedicated surface for the `48px` global context topbar, global navigation drawer, and module sidebar.
- **Panel & Floating Surface (`color-mix(in srgb, #FFFFFF 55%, #EFF1F5)` / `#1E1E2E` Mocha Base):** Crisp workspace tables, panels, modals, dropdowns, and drawers framed by `1px` `Surface 0` rules.
- **Surface Subtle (`#DCE0E8` Latte Crust / `#313244` Mocha Surface 0):** Table headers, hover highlights, command palette selection, active dark navigation pills, and inline monospace chips.
- **Structural Hairlines (`#CCD0DA` & `#BCC0CC` Latte Surface 0–1 / `#313244` & `#45475A` Mocha Surface 0–1):** Crisp `1px` structural dividers and form control outlines.
- **Typography Ink (`#4C4F69` & `#5C5F77` Latte Text–Subtext 1 / `#CDD6F4` & `#A6ADC8` Mocha Text–Subtext 0):** High-legibility primary copy and calm secondary metadata.
- **Catppuccin Blue Primary & Accent (`#1E66F5` on `#FFFFFF` / `#89B4FA` on `#11111B` Mocha Crust):** Drives primary CTA buttons, `<ConsoleBrandMark />` badge fill, active navigation indicators, interactive links, and keyboard focus rings.
- **Semantic States:** Derived from official Catppuccin `Green` (`#40A02B` / `#A6E3A1`), `Yellow` (`#DF8E1D` / `#F9E2AF`), and `Red` (`#D20F39` / `#F38BA8`) with `color-mix` tonal washes so every badge and alert banner meets WCAG AA (`>= 4.5:1`).

## Typography

Strictly two font families are used across the entire console:

- **Interface & Prose (`Geist Sans` with system CJK fallbacks):** Carries headings, navigation, form controls, and table cells with `tabular-nums` enabled so counts, timestamps, and quotas align vertically.
- **Technical Identifiers (`Geist Mono` / `JetBrains Mono`):** Reserved exclusively for canonical resource names (`projects/...`), `sa_` OAuth client IDs, secret prefixes, and CLI snippets.

Body views lock to four disciplined console steps (`24px` page title, `18px` section/dialog heading, `14px` standard control/table text, `13px` secondary metadata and monospace identifiers). Never render `< 13px` text above the fold or tracked-out `ALL CAPS` eyebrow kickers.

## Layout

The `48px` context topbar keeps the global menu button on the left at every width, alongside `<ConsoleBrandMark />`, organization and project selectors, search, appearance, and account controls. The global drawer overlays the workspace and closes on selection. It lists destinations in the current context, not their subpages.

- **Project overview:** Center the welcome heading, project name, copyable ID, organization, and quick access links on the open canvas. Do not reserve a sidebar column or add a statistics strip.
- **Module pages:** Show only the current module's navigation next to the workspace. Its header identifies the module and toggles between a `224px` sidebar and a `56px` icon rail. Below `md`, replace the rail with a dropdown beside the module name. Keep this menu distinct from the global drawer.
- **Content:** Center the fluid workspace within the remaining width (`max-width: 1320px`, `16px–32px` horizontal padding). Use page tabs for views of one resource, such as a service's configuration, revisions, logs, and events, not for switching resource types.

## Elevation & Depth

Depth is expressed through Catppuccin's native tonal planes (`Mantle` shell chrome framing `Base` workspace canvas and `Surface 0` `1px` structural hairlines) instead of diffuse card shadows. Floating overlays (dropdowns, command palette, dialogs, drawers) pair a `1px` structural rule with a subtle ambient shadow.

## Shapes

Controls, inputs, buttons, and menu items use a sharp `6px` (`rounded.md`) corner radius; panels, tables, dialogs, and drawers use `8px` (`rounded.lg`). Pill capsules (`9999px`) are avoided on buttons and navigation bars.

## Components

- **Navigation icons:** Use `16px` Lucide icons in menus, inheriting the label color. Reuse each destination's icon across surfaces. Give icon-only controls an accessible name and show rail labels on both hover and focus. Disabled items explain their state without requiring hover.
- **Tooltips & notifications:** Use the same floating surface, primary text, `1px` hairline, and subtle shadow as menus, with text at least `13px`. Match tooltip arrows to the surface. Keep notification text readable and pair semantic icon colors with a shape and message. Never invert the workspace colors to simulate a tooltip.
- **Buttons:** Primary actions use solid Catppuccin Blue contrast (`34px` default height); secondary actions use `1px` bordered surface buttons; destructive confirmations use Catppuccin Red (`danger-solid`).
- **Tables:** Single outer `1px` `Surface 0` rule on `surface` with `surface-subtle` header row, `1px` row dividers, and right-aligned row action menus—never wrap a bordered table inside another bordered card.
- **Forms & Drawers:** Explicit sentence-case labels, inline validation messages, and one-time secret modals that purge sensitive plaintext on close.

## Do's and Don'ts

- Do open every route directly with the `<h1>` page title, concise description, and at most one primary CTA button in the header row.
- Don't nest bordered cards inside bordered cards; separate sections with whitespace and `1px` horizontal dividers.
- Do render resource IDs, `oauth2_client_id`, and `secret_prefix` in `Geist Mono` with one-click copy feedback.
- Don't hardcode raw Hex colors in components or `globals.css`; consume semantic tokens exported from `DESIGN.md`.
- Don't use decorative non-interactive badges, `ALL CAPS` micro-kickers, or unprompted marketing hero banners.
- Do respect `@media (prefers-reduced-motion: reduce)` and scope CSS transitions to explicit `opacity`, `transform`, and `color` properties (`150ms–200ms` ease-out).
