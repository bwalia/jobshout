/** @type {import('tailwindcss').Config} */
module.exports = {
  darkMode: ["class"],
  content: [
    "./app/**/*.{ts,tsx}",
    "./components/**/*.{ts,tsx}",
    "./lib/**/*.{ts,tsx}",
  ],
  theme: {
    extend: {
      fontFamily: {
        sans: [
          "var(--font-sans)",
          "Helvetica Neue",
          "Arial",
          "sans-serif",
        ],
        display: [
          "var(--font-display)",
          "var(--font-sans)",
          "-apple-system",
          "BlinkMacSystemFont",
          "sans-serif",
        ],
        mono: [
          "var(--font-mono)",
          "ui-monospace",
          "SFMono-Regular",
          "Menlo",
          "Monaco",
          "Consolas",
          "monospace",
        ],
      },
      // Every size moved up a step. `base` was 14px, so anything written as
      // text-base — which is most of the app — rendered below the 16px that
      // browsers and iOS treat as normal body text. That single number was
      // why the dashboard and chat read small no matter what the components
      // asked for; fixing it here fixes every page at once.
      // rem, not px, so the "Text size" setting (html font-size) scales
      // every label. 2xs was 11px; 12px is the smallest we let text go.
      fontSize: {
        "2xs": ["0.75rem", { lineHeight: "1rem", letterSpacing: "0.02em" }],
        xs: ["0.8125rem", { lineHeight: "1.25rem" }],
        // sm is Daybook's 0.9rem: most labels and table cells are text-sm.
        sm: ["0.9rem", { lineHeight: "1.375rem" }],
        base: ["1rem", { lineHeight: "1.625rem" }],
        lg: ["1.125rem", { lineHeight: "1.6875rem" }],
        xl: ["1.25rem", { lineHeight: "1.8125rem", letterSpacing: "-0.01em" }],
        "2xl": ["1.5625rem", { lineHeight: "2.0625rem", letterSpacing: "-0.015em" }],
        "3xl": ["2rem", { lineHeight: "2.5rem", letterSpacing: "-0.02em" }],
        "4xl": ["2.5rem", { lineHeight: "2.9375rem", letterSpacing: "-0.022em" }],
      },
      colors: {
        border: {
          DEFAULT: "hsl(var(--border))",
          soft: "hsl(var(--border-soft))",
        },
        surface: "hsl(var(--card))",
        input: "hsl(var(--input))",
        ring: "hsl(var(--ring))",
        background: "hsl(var(--background))",
        foreground: "hsl(var(--foreground))",
        primary: {
          DEFAULT: "hsl(var(--primary))",
          foreground: "hsl(var(--primary-foreground))",
          tint: "hsl(var(--primary-tint))",
        },
        secondary: {
          DEFAULT: "hsl(var(--secondary))",
          foreground: "hsl(var(--secondary-foreground))",
        },
        destructive: {
          DEFAULT: "hsl(var(--destructive))",
          foreground: "hsl(var(--destructive-foreground))",
        },
        muted: {
          DEFAULT: "hsl(var(--muted))",
          foreground: "hsl(var(--muted-foreground))",
        },
        accent: {
          DEFAULT: "hsl(var(--accent))",
          foreground: "hsl(var(--accent-foreground))",
        },
        popover: {
          DEFAULT: "hsl(var(--popover))",
          foreground: "hsl(var(--popover-foreground))",
        },
        card: {
          DEFAULT: "hsl(var(--card))",
          foreground: "hsl(var(--card-foreground))",
        },
        gold: {
          DEFAULT: "hsl(var(--gold))",
          tint: "hsl(var(--gold-tint))",
        },
        sidebar: {
          DEFAULT: "hsl(var(--sidebar))",
          foreground: "hsl(var(--sidebar-foreground))",
          accent: "hsl(var(--sidebar-accent))",
          muted: "hsl(var(--sidebar-muted))",
          border: "hsl(var(--sidebar-border))",
        },
        // Task states on the dashboard: a strong hue plus a pill pair.
        progress: {
          DEFAULT: "hsl(var(--progress))",
          pill: "hsl(var(--progress-pill))",
          "pill-foreground": "hsl(var(--progress-pill-foreground))",
        },
        done: {
          DEFAULT: "hsl(var(--done))",
          pill: "hsl(var(--done-pill))",
          "pill-foreground": "hsl(var(--done-pill-foreground))",
        },
        warning: {
          box: "hsl(var(--warning-box))",
          border: "hsl(var(--warning-box-border))",
          foreground: "hsl(var(--warning-box-foreground))",
        },
        banner: {
          DEFAULT: "hsl(var(--banner))",
          foreground: "hsl(var(--banner-foreground))",
        },
        // JIRA-aligned status palette — used by the agent board and any other
        // ticket-style surface to keep state colours consistent.
        status: {
          todo:     "hsl(var(--status-todo))",
          progress: "hsl(var(--status-progress))",
          review:   "hsl(var(--status-review))",
          done:     "hsl(var(--status-done))",
          blocked:  "hsl(var(--status-blocked))",
          idle:     "hsl(var(--status-idle))",
        },
        // Signal Room accent + live-status hues (the broadcast language).
        signal: {
          DEFAULT: "hsl(var(--signal))",
          live:    "hsl(var(--signal-live))",
          warn:    "hsl(var(--signal-warn))",
          error:   "hsl(var(--signal-error))",
          info:    "hsl(var(--signal-info))",
        },
      },
      borderRadius: {
        xl: "var(--radius)",
        lg: "calc(var(--radius) - 2px)",
        md: "calc(var(--radius) - 4px)",
        sm: "calc(var(--radius) - 6px)",
        card: "var(--radius-card)",
        button: "var(--radius-button)",
      },
      minHeight: { touch: "2.75rem" },
      minWidth: { touch: "2.75rem" },
      boxShadow: {
        // Daybook's soft navy shadow.
        card: "0 1px 2px rgba(20, 33, 61, 0.05), 0 4px 14px rgba(20, 33, 61, 0.04)",
        "card-hover": "0 1px 2px rgba(20, 33, 61, 0.06), 0 8px 24px rgba(20, 33, 61, 0.08)",
        // Kept as no-ops so existing class names don't break; glows removed.
        signal: "none",
        "glow-live": "none",
      },
    },
  },
  plugins: [require("tailwindcss-animate"), require("@tailwindcss/typography")],
};
