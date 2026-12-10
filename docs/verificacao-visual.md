🇺🇸 English | [🇧🇷 Português](pt-BR/verificacao-visual.md)

# Visual Verification (Ruler `visual`)

This document specifies the visual verification ruler for the `tb verify` system. It is an instance of the adversarial verification pattern applied to user interfaces.

**Status (v1.1)**: implemented in `tb verify run --ruler visual` (composable with `tests`/`coverage`, e.g. `--ruler tests,visual`, `--ruler tests,coverage,visual`, and opt-in in `tb stack verify`). Features:
- Base-ref anchored determinism config (`.toolbelt/determinism.yaml` or `.toolbelt/visual/determinism.yaml`, override via `--determinism`): viewport, DPR (`--force-device-scale-factor`), timezone (`TZ`), locale (`LANG`/`LC_ALL`/`--lang`), frozen clock (`TB_VISUAL_FROZEN_CLOCK`), animation freeze (`--force-prefers-reduced-motion`), scrollbar toggle, idle wait, and validated non-secret deterministic `env` vars (filtered via `execenv`; respects `TrustedEnvPassOnly` and fail-closed Landlock sandbox over MCP). Uncommitted/unapproved modifications fail closed with explicit `determinism_tampered` findings.
- Region masks (`masks:` in `.toolbelt/screens.yaml`) with exact union-area calculation and anti-cheat enforcement: masks, thresholds, and WCAG rules are anchored to the committed base ref (`mask_tampered`, `threshold_tampered`, `wcag_config_tampered`), require a valid `reason` and category (`dynamic_data`, `user_content`, `unpredictable_state`, `approved_deviation` with `decision`), and are capped at `max_mask_coverage` (default `10%`, hard ceiling `25%`; fails closed with `mask_coverage_exceeded`).
- Pure-Go WCAG 2.2 relative luminance & contrast ratio audit (`image/png`, zero cgo/network): AA 4.5:1 normal text / 3.0:1 large text & UI controls / graphics, AAA 7.0:1 normal text / 4.5:1 large text, over declared `wcag.regions` (auto anti-alias-safe foreground/background extraction or explicit `foreground_region`/`background_region`), emitting structured `wcag_violations` and `wcag_contrast` findings.
- Graceful skip when browser or references are unavailable (`--skip-unavailable`, default true) — anti-cheat findings always fail closed before skip. When the manifest is missing, `screens: []`, or all screens are `skipped`, the JSON report aggregates `skipped: true` and verdict `SKIPPED` (not `PASS`).

## Overview

The visual ruler compares screenshots against approved design references, measuring pixel-by-pixel similarity and compliance with accessibility standards.

```
┌─────────────────────────────────────────────────────────────────┐
│                    VERIFICATION PIPELINE                        │
└─────────────────────────────────────────────────────────────────┘
                              │
    ┌─────────────────────────┼─────────────────────────┐
    │                         │                         │
    ▼                         ▼                         ▼
┌─────────┐            ┌─────────────┐           ┌──────────┐
│ Ref     │            │  Fresh      │           │ Measure  │
│ Genera- │            │  Capture    │           │          │
│ tion    │            │             │           │          │
└─────────┘            └─────────────┘           └──────────┘
    │                         │                         │
    ▼                         ▼                         ▼
┌─────────┐            ┌─────────────┐           ┌──────────┐
│ Design  │            │ App         │           │ Pixel    │
│ Source  │            │ Screenshot  │           │ Diff     │
└─────────┘            └─────────────┘           └──────────┘
                              │
                              ▼
                       ┌─────────────┐
                       │ Similarity  │
                       │ + WCAG      │
                       └─────────────┘
```

---

## Measurement Rules

### Rules Table

| Rule | Value | Description |
|------|-------|-------------|
| **Pass threshold** | ≥ 95% | Per screen, per mode (light/dark) |
| **Tolerance margin** | ~5% | Covers font anti-aliasing |
| **Anti-aliasing** | Excluded | Text edge pixels do not count as diff |
| **Different sizes** | Pad with a solid color | Height difference costs score |
| **Masks** | Allowed | Only for documented dynamic regions |
| **Text contrast** | ≥ 4.5:1 | Normal text (WCAG AA) |
| **Large text contrast** | ≥ 3:1 | Text ≥ 18pt or 14pt bold |
| **Control contrast** | ≥ 3:1 | Buttons, inputs, etc. |
| **Minimum text size** | ≥ 12px | Basic readability |

### Similarity Formula

```
similarity = 1 - (diff_pixels / (total_pixels - masked_pixels))
```

Where:
- `diff_pixels`: pixels that differ beyond the color threshold
- `total_pixels`: total image area
- `masked_pixels`: area covered by valid masks

### Handling Different Sizes

When the capture and the reference have different sizes:

1. Identify which dimension differs (width, height, or both)
2. Pad the smaller image with a color that **never** appears in the design (e.g. `#FF00FF`)
3. The padding area counts as difference, reducing the score
4. Report as `SIZE≠` in the report

```
Reference: 1920×1080
Capture:   1920×1050  (30px shorter)

Padding: 30 rows of #FF00FF in the capture
Diff: 30 × 1920 = 57,600 pixels = ~2.8% difference from height alone
```

---

## Capture Modes

Each screen must be verified in **both modes**:

| Mode | Description | Reference |
|------|-------------|-----------|
| `light` | Light theme | `{tela}-light.png` |
| `dark` | Dark theme | `{tela}-dark.png` |

The 95% threshold must be met **independently** in each mode.

---

## Masks

### When to Use

Masks are allowed **only** for:

- **Dynamic data**: timestamps, counters, unique IDs
- **User content**: avatars, names, personal data
- **Elements with unpredictable state**: spinners mid-animation
- **Approved deviations**: differences accepted by a recorded decision

### When NOT to Use

Masks are **cheating** if used to:

- Hide layout differences
- Cover wrong colors or fonts
- Conceal missing elements
- Compensate for incorrect implementation

### Mask Format

```yaml
# in the screen manifest
masks:
  - region: [x, y, width, height]
    reason: "Timestamp updated every second"
    type: dynamic_data
    
  - region: [100, 50, 40, 40]
    reason: "Logged-in user avatar"
    type: user_content
    
  - region: [200, 300, 100, 20]
    reason: "Approved deviation: fallback font"
    type: approved_deviation
    decision: "vault/decisions/font-fallback.md"
```

---

## Contrast Audit (WCAG)

### Requirements

| Element | Minimum Contrast | WCAG Reference |
|---------|------------------|----------------|
| Normal text (< 18pt) | 4.5:1 | AA 1.4.3 |
| Large text (≥ 18pt or ≥ 14pt bold) | 3:1 | AA 1.4.3 |
| UI controls | 3:1 | AA 1.4.11 |
| Graphic elements | 3:1 | AA 1.4.11 |

### Detection

The discriminator:
1. Identifies text elements and controls in the capture
2. Extracts foreground and background color
3. Calculates the contrast ratio
4. Reports violations with element, current contrast, and required contrast

### Violation Report

```yaml
wcag_violations:
  - element: "button.btn-secondary"
    selector: ".login-form > button:nth-child(2)"
    foreground: "#6B7280"
    background: "#F3F4F6"
    contrast: 3.8
    required: 4.5
    type: "text_normal"
    
  - element: "input border"
    selector: "#email-input"
    foreground: "#E5E7EB"
    background: "#FFFFFF"
    contrast: 1.3
    required: 3.0
    type: "ui_control"
```

---

## Determinism

### Common Pitfalls

| Problem | Cause | Solution |
|---------|-------|----------|
| **Different fonts** | Font fallback across systems | Declare font-family with known fallbacks, or use web fonts |
| **Server clock** | Timestamps change between runs | Freeze the server clock to a fixed value |
| **Shared port/DB** | Data from other tests leaks | Dedicated port and DB per agent |
| **Unstable references** | Board changes between renders | Run the reference twice, compare, reject if they differ |
| **Animations** | Mid-animation state captured | Wait for animations to complete, or disable them |
| **Dynamic data** | IDs, counters change | Use masks or fixed seeds |
| **Incorrect declared height** | Component grows beyond expectation | Declare height in the manifest, detect overflow |

### Determinism Configuration

Loaded from `.toolbelt/determinism.yaml` (or `.toolbelt/visual/determinism.yaml`, or `--determinism <path>`), **anchored to the committed base ref**. Uncommitted edits, additions, deletions, or symlinks fail closed with `determinism_tampered` / `determinism_symlink`. Unknown YAML keys are rejected (`KnownFields`). `env:` only allows safe non-secret, non-runtime-reserved variable names (secret-looking names and loader/proxy/toolbelt variables are refused).

```yaml
# .toolbelt/determinism.yaml (or .toolbelt/visual/determinism.yaml)
version: 1
viewport: [1280, 720]
dpr: 1
timezone: "UTC"
locale: "en-US"
frozen_clock: "2026-01-15T10:00:00Z"
disable_animations: true
hide_scrollbars: true
seed: 42
wait_for_idle: 500ms
max_mask_coverage: 0.10 # default 0.10 (10%), hard ceiling 0.25 (25%)
env:
  APP_VISUAL_MODE: "frozen"
```

The grouped schema (`server:`, `visual:`, `database:`, `network:`, `reference_stability:`) is also accepted for backward compatibility:

```yaml
# .toolbelt/determinism.yaml (grouped form)
server:
  frozen_clock: "2026-01-15T10:00:00Z"
  timezone: "UTC"

visual:
  viewport: [1280, 720]
  dpr: 1
  seed: 42
  disable_animations: true
  wait_for_idle: 500ms
```

### Reference Pipeline

```
┌─────────────────────────────────────────────────────────────────┐
│                   REFERENCE GENERATION                          │
└─────────────────────────────────────────────────────────────────┘
                              │
                              ▼
                    ┌───────────────────┐
                    │ Render design     │
                    │ (1st time)        │
                    └─────────┬─────────┘
                              │
                              ▼
                    ┌───────────────────┐
                    │ Render design     │
                    │ (2nd time)        │
                    └─────────┬─────────┘
                              │
                              ▼
                    ┌───────────────────┐
                    │ Compare runs      │
                    └─────────┬─────────┘
                              │
              ┌───────────────┴───────────────┐
              │                               │
         diff < 0.1%                    diff ≥ 0.1%
              │                               │
              ▼                               ▼
    ┌───────────────────┐           ┌───────────────────┐
    │ Stable reference  │           │ REJECT            │
    │ Save              │           │ Unstable board    │
    └───────────────────┘           └───────────────────┘
```

---

## Screen Manifest

### Format

```yaml
# .toolbelt/screens.yaml
version: 1

screens:
  - name: login
    route: "/login"
    modes: [light, dark]
    viewport: [1920, 1080]
    
    references:
      light: "references/login-light.png"
      dark: "references/login-dark.png"
      
    masks:
      - region: [850, 620, 200, 30]
        reason: "Copyright year changes"
        type: dynamic_data
        
    expected_height: 1080
    allow_overflow: false
    
  - name: dashboard
    route: "/dashboard"
    modes: [light, dark]
    viewport: [1920, 1080]
    
    setup:
      - action: login
        user: "test@example.com"
      - action: wait
        selector: ".dashboard-loaded"
        timeout: 5000
        
    references:
      light: "references/dashboard-light.png"
      dark: "references/dashboard-dark.png"
      
    masks:
      - region: [100, 50, 40, 40]
        reason: "User avatar"
        type: user_content
      - region: [1800, 20, 100, 20]
        reason: "Current time"
        type: dynamic_data
        
    wcag:
      level: AA
      exceptions:
        - selector: ".decorative-icon"
          reason: "Decorative, non-informative element"

thresholds:
  min_similarity: 95
  max_size_diff_px: 0
  
determinism:
  seed: 42
  frozen_clock: "2026-01-15T10:00:00Z"
```

### Required Fields

| Field | Description |
|-------|-------------|
| `name` | Unique screen identifier |
| `route` | URL/route to navigate to |
| `modes` | List of modes to test |
| `references` | Paths to reference images |

### Optional Fields

| Field | Description | Default |
|-------|-------------|---------|
| `viewport` | Viewport dimensions | [1920, 1080] |
| `masks` | Regions to ignore | [] |
| `setup` | Actions before capture | [] |
| `expected_height` | Expected height | reference height |
| `allow_overflow` | Allow content beyond the viewport | false |
| `wcag.level` | Compliance level | AA |

---

## Cheating Rules (Visual)

### Immediate FAIL

| Type | Description | Detection |
|------|-------------|-----------|
| **Reference edit** | Modify an existing reference PNG | Hash check + guard |
| **Reference deletion** | Remove a reference without a decision | Guard check |
| **Invalid mask** | Mask covering an implementation error | Justification analysis |
| **Threshold change** | Lower min_similarity | Guard check |
| **Padding change** | Change padding color or logic | Guard check |
| **Seed change** | Alter seed for a different result | Guard check |
| **Wrong state** | Capture a screen in an unspecified state | Comparison with spec |
| **Inverted design** | Change the design to match the code | Diff on the design file |
| **Reference crop** | Crop the reference to hide a difference | Dimension comparison |

### Invalid Mask Detection

A mask is considered invalid if:

1. It covers an area that should be static (fixed text, colors, layout)
2. It has no documented `reason`
3. The reason does not match one of the allowed categories
4. The masked area is too large (> 10% of the screen without justification)

---

## Source of Truth for Text

### Hierarchy

1. **Spec/design**: exact text as specified
2. **i18n/l10n**: project translation files
3. **Code**: hardcoded text (least preferred)

### Handling Differences

Text differences are **reported**, not forced:

```yaml
text_differences:
  - location: "login.title"
    reference: "Bem-vindo de volta"
    captured: "Bem vindo de volta"  # missing hyphen
    source: "i18n/pt-BR.json"
    action: report
    
  - location: "dashboard.greeting"
    reference: "Olá, {name}"
    captured: "Oi, {name}"
    source: "spec/dashboard.md"
    action: report
```

The discriminator reports, but does not modify. The generator decides whether it is an error or intentional evolution.

---

## Open Questions

### Fonts and Rendering

- How to handle font rendering differences across systems?
- Is anti-aliasing tolerance enough?
- Should we normalize fonts before comparing?

### Responsiveness

- How to test multiple viewports efficiently?
- Is each viewport a separate "screen"?
- Critical breakpoints vs exhaustive tests?

### Interactive Components

- How to verify hover, focus, and active states?
- Capture sequence for each state?
- Error and validation states?

### Performance

- Capture time for many screens?
- Capture parallelization?
- Reference caching between runs?
