---
version: alpha
name: "FrameVault"
description: "A self-hosted video studio with a quiet production workspace and a cinematic public introduction."
colors:
  primary: "#171b1d"
  paper: "#ffffff"
  canvas: "#f7f8f8"
  line: "#d9dfe0"
  muted: "#536067"
  error: "#a42f29"
typography:
  sans:
    fontFamily: "Segoe UI, -apple-system, BlinkMacSystemFont, Helvetica Neue, sans-serif"
  display:
    fontFamily: "Georgia, Times New Roman, serif"
  mono:
    fontFamily: "ui-monospace, monospace"
rounded:
  DEFAULT: "8px"
spacing:
  public-page-max: "1350px"
components:
  primary-button:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.paper}"
    rounded: "{rounded.DEFAULT}"
  input:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.primary}"
    rounded: "{rounded.DEFAULT}"
  page:
    backgroundColor: "{colors.canvas}"
    textColor: "{colors.primary}"
  secondary-copy:
    backgroundColor: "{colors.canvas}"
    textColor: "{colors.muted}"
  divider:
    backgroundColor: "{colors.line}"
  field-error:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.error}"
---

# FrameVault design context

## Overview

FrameVault is a self-hosted studio for creating video clips and connected five-scene stories, shared by invited members. `docs/frontend-redesign.md` describes the established authenticated workspace. The public landing and account pages extend that identity rather than redesigning the workspace.

The public page takes its cue from a storyboard: a single cinematic image divided into five frames, reflecting the real five-scene story format. The imagery is illustrative, not an example of a customer's output. Account screens use the same image more quietly and keep form actions direct. The audience and interface language are currently English; no specific market has been established. Layout supports both phone and desktop without assuming a primary device.

The public runtime source of truth is `internal/webui/static/public.css`; its custom properties implement the colors above. The authenticated workspace keeps its existing tokens in `internal/webui/static/styles.css` as documented in `docs/frontend-redesign.md`. This file records visual intent; it does not generate tokens.

## Colors

Ink on paper is the primary contrast. Canvas and line keep larger surfaces quiet. Image-derived blue-gray connects public pages to the studio, with the shared-studio section on `#e4ebed`. Muted copy must remain legible; error uses a dark red with an accompanying text message. The existing workspace remains monochrome. Only the light theme is implemented; forced-colors mode retains system controls and focus.

## Typography

Use the existing system sans for navigation, interface copy, and forms. On public storytelling headings only, a restrained Georgia italic marks a phrase within the larger sans heading. The system sans remains the fallback. Labels and task-critical controls use at least 14px, with body explanations generally 16px. Content is concise, sentence case, and factual about capabilities.

## Layout

Public content is centered in a maximum 1350px shell with generous outside margins; the storyboard carries the visual emphasis. Process steps become a single column on phones. Sign-in and signup place a quiet image panel beside a readable single-column form on wider screens; on phones the form and brand take priority. Maintain a 320px minimum supported width, reserve image dimensions, and prevent overflow and layout shifts.

## Elevation & Depth

Use contrast, whitespace, and hairline dividers for hierarchy. Public surfaces do not need ornamental shadows. The cinematic image and its restrained overlay provide the main depth.

## Shapes

Controls use the 8px radius established for functional elements in the workspace; public image edges stay square to suggest a frame. Reuse the existing FrameVault mark.

## Components

Primary actions are dark, filled buttons; secondary account-provider actions are white with a border. Forms use persistent labels, visible focus, inline errors associated with the field, and plain-text status messages. Preserve button dimensions while busy. Password fields support reveal/hide and password managers. Disabled Google actions state when the provider is unavailable. Invitation copy explains that members share work and settings.

Honor reduced-motion preferences. Icons support nearby text; do not rely on color or an icon alone for essential status. The five-frame motif should remain legible without animation.

## Content guardrails

Use the storyboard to explain the real five-scene format. Describe self-hosting, invitations, shared work, available outputs, and manual publishing accurately. Keep expressive marketing typography on public pages; authenticated workflows use the established workspace typography.
