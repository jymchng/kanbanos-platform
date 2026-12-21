---
name: KanbanOS
description: Configurable work orchestration console, set as a working card catalogue.
colors:
  paper-ground: "#F1EBDD"
  paper-raised: "#FAF6EA"
  paper-panel: "#E8E0CC"
  ink: "#1B1811"
  ink-soft: "#4A4333"
  ink-muted: "#5C5340"
  ink-faint: "#6E644C"
  rule: "#DDD2B8"
  rule-strong: "#C6B896"
  oxblood-stamp: "#8E2A22"
  oxblood-wash: "#F6E7E1"
  filed-green: "#3D6B4F"
  ochre: "#A8731F"
  prussian: "#2C5677"
  vermilion: "#A33226"
  violet-ink: "#5B3A6B"
typography:
  display:
    fontFamily: "Archivo, ui-sans-serif, system-ui, sans-serif"
    fontSize: "1.5rem"
    fontWeight: 700
    lineHeight: 1.2
    letterSpacing: "-0.02em"
  body:
    fontFamily: "Archivo, ui-sans-serif, system-ui, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: 1.5
  label:
    fontFamily: "Courier Prime, ui-monospace, Menlo, monospace"
    fontSize: "0.625rem"
    fontWeight: 700
    lineHeight: 1.4
    letterSpacing: "0.14em"
rounded:
  sm: "1px"
  md: "2px"
  lg: "3px"
  xl: "4px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "12px"
  lg: "16px"
  xl: "24px"
components:
  button-primary:
    backgroundColor: "{colors.oxblood-stamp}"
    textColor: "#FFFDF6"
    rounded: "{rounded.md}"
    padding: "0 12px"
    height: "32px"
    typography: "{typography.body}"
  button-primary-hover:
    backgroundColor: "#A3362B"
    textColor: "#FFFDF6"
  button-outline:
    backgroundColor: "transparent"
    textColor: "{colors.ink}"
    rounded: "{rounded.md}"
    padding: "0 12px"
    height: "32px"
  button-destructive:
    backgroundColor: "transparent"
    textColor: "{colors.vermilion}"
    rounded: "{rounded.md}"
    padding: "0 12px"
    height: "32px"
  input:
    backgroundColor: "{colors.paper-raised}"
    textColor: "{colors.ink}"
    rounded: "{rounded.md}"
    padding: "0 10px"
    height: "32px"
  card:
    backgroundColor: "{colors.paper-raised}"
    textColor: "{colors.ink}"
    rounded: "{rounded.md}"
    padding: "12px 16px"
  badge-stamp:
    backgroundColor: "#F6E7E1"
    textColor: "#7C211C"
    rounded: "{rounded.sm}"
    padding: "2px 6px"
    typography: "{typography.label}"
  nav-item-active:
    backgroundColor: "{colors.paper-ground}"
    textColor: "{colors.ink}"
    rounded: "{rounded.md}"
    padding: "6px 8px"
  popover:
    backgroundColor: "{colors.paper-raised}"
    textColor: "{colors.ink}"
    rounded: "{rounded.md}"
    padding: "0"
---

# Design System: KanbanOS

## Overview

**Creative North Star: "The Reading Room"**

KanbanOS is a working card catalogue, not a dashboard with a coat of paint. The people who use it are running an organization's whole work system -- hierarchy, workflows, boards, entities, agents -- so the interface borrows the one institution built for holding many records in order: the reading room, its drawer cabinet, its typed index cards, and the rubber stamp that marks a record's state. Every surface is paper you can trust: warm, ruled, and legible at a glance.

The world enters through exactly four contributions: **type**, **palette**, **density**, and the **stamp**. It never supplies navigation or controls -- the sidebar is still a sidebar, the table is still a table, the dialog is still a dialog. A catalogue card is a container with a typed header and ruled fields; a drawer label is a section heading; a stamp is a state. Nothing is costumed as a card-catalogue mechanism it isn't.

Rejected: the slate-and-indigo SaaS console with glassy gradients, glowing accents, and floating rounded cards. Also rejected: any literal skeuomorphism -- no wood grain, no brass textures, no fake paper shadows.

**Key Characteristics:**
- Warm paper ground with near-black ink and oxblood as the single primary mark.
- Archivo for interface and display; Courier Prime for every label, number, ID and timestamp.
- Squared 2px corners, hairline rules, and no decorative gradients or glass.
- State colours are archival inks: filed green, ochre, prussian, vermilion, violet.
- One signature move: the stamp -- slightly rotated, ink-bordered, always carrying meaning.

## Colors

A paper palette with one committed stamp colour and a small set of archival state inks.

### Primary
- **Oxblood Stamp** (#8E2A22): the system's one accent -- primary buttons, active navigation text, focus rings, selected rows, the `stamp` mark. Hover is a lighter ink (#A3362B).
- **Oxblood Wash** (#F6E7E1): the tint behind selected rows and `indigo` badges; never the ground of a whole page.

### Neutral
- **Paper Ground** (#F1EBDD): the page and the recessed nav item; the desk.
- **Paper Raised** (#FAF6EA): cards, popovers, dialogs, inputs, and the shell's header and cabinet; the card.
- **Paper Panel** (#E8E0CC): secondary panels and table headers where a step down is needed.
- **Ink** (#1B1811): primary text. **Ink Soft** (#4A4333) secondary. **Ink Muted** (#5C5340) metadata. **Ink Faint** (#6E644C) timestamps and placeholders.
- **Rule** (#DDD2B8) hairlines and dividers; **Rule Strong** (#C6B896) input borders and dotted leaders.

### Tertiary
- **Filed Green** (#3D6B4F), **Ochre** (#A8731F), **Prussian** (#2C5677), **Vermilion** (#A33226), **Violet Ink** (#5B3A6B): state inks for badges, WIP warnings, agent identity and destructive marks. They are only ever used where a state really exists.

### Named Rules
**The One Stamp Rule.** Oxblood is the mark of the system, not a mood. It appears on the primary action, the active location, and the stamp -- and nowhere else twice in the same region.

**The Paper Only Rule.** No surface is dark for drama. If a region needs separation, it gets a hairline, a step of paper tone, or space -- never a black panel or a glow.

## Typography

**Display / Body Font:** Archivo (variable 400-700), fallback ui-sans-serif, system-ui.
**Label / Mono Font:** Courier Prime (400/700), fallback ui-monospace, Menlo.

Archivo is a warm, slightly squared grotesque that holds up at dense table sizes; its bold weights carry the catalogue headings. Courier Prime is the typewriter of the index card: it sets every all-caps label, count, ID, timestamp and code value, which makes numbers align like a ledger.

### Hierarchy
- **Display** (700, 24px, 1.2, -0.02em): workspace and login titles only.
- **Title** (600, 13-14px, 1.4): card and section titles; board and task-list headings run 700 uppercase at 13px with 0.12em tracking.
- **Body** (400, 13-14px, 1.5): table cells, descriptions, form values; measure stays under ~75ch.
- **Label** (700, 10px, 0.14em, uppercase, Courier Prime): section labels, field labels, badges, buttons' metadata, counts, timestamps.
- **Code** (400, 12px, Courier Prime): JSON, keys, IDs, and the MCP snippet block.

## Layout

Fixed shell: a 56px top bar and a 256px left drawer stack on desktop; below 768px the cabinet becomes a slide-over (`min(18rem, 86vw)`) and the workspace select takes the remaining header width. Content pages use a 1152px max measure with 16px mobile / 24px desktop gutters. Work surfaces are dense and full-height; readable surfaces are centered. Vertical rhythm is 4px-based: 4/8/12/16/24 with more space above a section heading than below it. Tables and board trays scroll horizontally inside their own containers; the page itself never scrolls sideways.

## Elevation & Depth

Depth is paper, not light: one hairline border, one tonal step, and at most a short soft shadow. Popovers, dialogs and drawers get the deepest layer because they leave the page.

**Shadow Vocabulary**
- `shadow-sm` (`0 1px 0 rgba(27,24,17,0.04)`): cards and nav items at rest.
- `shadow-md` (`0 1px 3px rgba(27,24,17,0.12)`): the header's floating controls.
- `shadow-xl` (`0 4px 14px -2px rgba(27,24,17,0.20)`): notification and account sheets, drop-choice popover.
- `shadow-2xl` (`0 10px 30px -6px rgba(27,24,17,0.28)`): dialogs and drawers over the warm scrim `#1B1811` at 50%.

## Shapes

Everything is a rectangle of paper: 2px corners are the default (`rounded`), 1px for badges, 3px for dialogs and large cards, 4px for chips. Circles are reserved for identity (avatar initials) and status dots. Borders are 1px hairlines; the stamp is the only 1.5px border. No pill shapes for actions, no blobs.

## Components

**Buttons.** Squared labels, 32px tall, 12px side padding. Primary is a solid oxblood block with paper-white text (hover: lighter oxblood). Secondary and outline are paper with a rule-strong border. Ghost is text only. Destructive is an outline vermilion that stays outline until hover or focus deliberately fills it -- destructive actions are never dressed as ordinary ones.

**Inputs & Selects.** Paper-raised wells, 32px tall, 1px rule-strong border, inset shadow, 14px Archivo. Focus turns the border oxblood with a 1px oxblood ring; the caret and native checkbox/radio accents are oxblood. Labels above fields are Courier Prime 10px uppercase, never sentence case.

**Cards.** Paper-raised, 1px rule border, 2px radius, 12-16px padding. A card header is a typed line (Courier, 10px, uppercase) divided from the body by a hairline. Nested cards are forbidden; use a divided section instead.

**Badges (stamps).** Courier Prime 10px bold uppercase on a pale state wash with a matching 1px border and 1px radius. They read as stamped codes: TASK, HIGH, READY, ACTIVE. A count badge is the same stamp in oxblood.

**Navigation.** The cabinet: sections are drawers labelled in Courier Prime 10px uppercase with a hairline running to a count; items are 13px Archivo with a 6px square index mark that fills oxblood when active. Active item lifts to paper ground with a hairline border -- never a one-sided color bar.

**Tables.** Ledger rules: Courier Prime 10px uppercase headers on a paper-panel ground with a 2px bottom rule, rows divided by 1px hairlines, hover a half-step of paper. IDs and numbers in Courier Prime; titles in Archivo.

**Top bar & sheets.** 56px paper-raised bar: wordmark in a brass-framed label holder, workspace as a bordered select, then requests and borrower card. On phones both menus become full-width sheets pinned under the bar (`left/right 8px`) and close on outside tap or Escape; the drawer slides in from the left. The notification badge is a small rotated oxblood stamp.

**Signature: the stamp.** A 1.5px ink border, 10px Courier Prime bold uppercase, tracking 0.14em, rotated -2deg. It marks the workspace status, an empty drawer, a count, a verdict. It is the one element allowed to sit off-square.

## Do's and Don'ts

### Do:
- **Do** set every label, count, ID and timestamp in Courier Prime 10px uppercase with 0.14em tracking.
- **Do** use `#8E2A22` for exactly one primary mark per region and `#F1EBDD`/`#FAF6EA` as the only page grounds.
- **Do** keep corners at 2px and separate regions with 1px `#DDD2B8` hairlines or a step of paper tone.
- **Do** keep destructive actions as outline vermilion (`#A33226`) until hover or focus.
- **Do** let tables and board columns scroll horizontally inside their own container while the page stays fixed-width.
- **Do** give popovers on phones `left: 8px; right: 8px` under the 56px bar instead of an absolute width anchored to a button.

### Don't:
- **Don't** reintroduce slate/indigo SaaS defaults, gradient text, glass, glow, or neon on dark.
- **Don't** use a one-sided colour bar (left border, inset shadow strip, pseudo-element) as a selection or status mark; use a full border, tint, or leading index mark.
- **Don't** use wood, brass, or paper textures as literal skeuomorphism; the world is type, palette, density and the stamp only.
- **Don't** round actions into pills or nest cards inside cards.
- **Don't** put state inks on decoration; green, ochre, prussian, vermilion and violet only mark a real state.
- **Don't** drop a fixed-width popover (`w-80` and friends) into a header without a phone-width constraint.
