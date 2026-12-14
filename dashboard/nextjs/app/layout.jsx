import "./globals.css";
import { THEME_INIT_SCRIPT } from "@/lib/theme";

export const metadata = {
  title: "Veyra Console",
  description: "Developer console for a locally running Veyra database.",
};

/**
 * Root layout: just the document shell. AppShell (sidebar nav) is
 * applied by app/(dashboard)/layout.jsx instead of here, so /login can
 * render as a bare, unauthenticated page without the dashboard chrome
 * around it.
 *
 * Light is the default theme (no class on <html>); the inline script
 * below runs before React hydrates and adds "dark" only if a prior
 * ThemeToggle choice is stored, so a returning dark-mode user never
 * sees a flash of light first. See lib/theme.js.
 */
export default function RootLayout({ children }) {
  return (
    <html lang="en">
      <head>
        <script dangerouslySetInnerHTML={{ __html: THEME_INIT_SCRIPT }} />
      </head>
      <body>{children}</body>
    </html>
  );
}
