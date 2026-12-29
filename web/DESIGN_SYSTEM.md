# rollpin UI Design System Specification

Synthesized from **Apple HIG** (base: clarity, deference, typography, accessibility), **Microsoft Fluent 2** (4px spacing grid & semantic design tokens), **Ant Design** (24-column dashboard grid), **Google Material 3** (compact/medium/expanded adaptive breakpoints), **Atlassian Design System** (8px macro whitespace rhythm), and **IBM Carbon** (structured grids & calm operational density).

## 1. Spacing Scale (Strict 4px Base — Never Mix Scales)

| Token | Value | Usage |
| --- | --- | --- |
| `--space-1` | `4px` | Icon-to-label micro gaps, compact badge padding |
| `--space-2` | `8px` | Sibling chip gaps, button internal gaps, input padding-y |
| `--space-3` | `12px` | Control horizontal padding, tight stack gaps |
| `--space-4` | `16px` | Card/panel padding, standard grid gutter |
| `--space-5` | `20px` | Modal body padding |
| `--space-6` | `24px` | Major section separation (Atlassian 8px rhythm) |
| `--space-8` | `32px` | Page vertical rhythm & modal header/footer breathing room |

## 2. Type Scale (Apple HIG Hierarchy, Tabular Numerals, Min 12px)

| Token | Size / Line-Height | Weight | Usage |
| --- | --- | --- | --- |
| `--text-xs` | `12px / 16px` | 500–600 | Metadata, badges, table headers, timestamps |
| `--text-sm` | `13px / 20px` | 400–500 | Monospace tags, secondary descriptions, diff lines |
| `--text-base` | `14px / 20px` | 400–600 | Primary labels, controls, buttons, inputs |
| `--text-md` | `16px / 24px` | 600 | Project group headers, modal titles |
| `--text-lg` | `20px / 28px` | 600 | App brand title |
| `--text-xl` | `28px / 32px` | 600 | KPI figures (`tabular-nums`) |

## 3. Adaptive Breakpoints & 24-Column Grid (Material 3 + Ant Design)

- **Compact (`< 600px`):** Phones & narrow split panes (e.g., 440px T3 preview). KPI grid uses 2×12 columns; service rows stack cleanly into 2 predictable rows (identity+signals, version+actions) with zero orphan wraps.
- **Medium (`600px – 959px`):** 24-column grid, 4×6-column KPI strip, side-by-side filter toolbar.
- **Expanded (`>= 960px`):** Full 24-column operational dashboard (`max-width: 1120px`), structured horizontal service rows aligned on a clean grid.

## 4. Brand Identity, Materiality & Accessibility

- **Logo (`RollpinLogo` / `favicon.svg` / `docs/logo.svg`):** Inspired by an ISO-8752 slotted spring pin cross-section — a chamfered split C-collar housing a locked Signal Vermilion core pin and expansion slot key.
- **Materiality & Palette:** Anodized Graphite dark mode (`#111110` -> `#191816` -> `#23221F`, default) and Warm Alabaster light mode (`#EFECE6` -> `#FAF8F4` -> `#F2EFE9`), accented with International Signal Orange (`#F05A22` dark / `#DC4B16` light).
- **Typography:** `IBM Plex Sans` + `IBM Plex Mono` with graceful system fallbacks.
- **Semantic Color & Accessibility:** Semantic colors (emerald/blue/amber/crimson) are reserved strictly for status/severity/risk and left-edge rack rails. Minimum interactive target height: `36px` desktop, `44px` on coarse touch pointers; `:focus-visible` `2px` rings and full ARIA tablist/dialog roles throughout.
