import "./globals.css";

export const metadata = {
  title: "Veyra Console",
  description: "Developer console for a locally running Veyra database.",
};

/**
 * Root layout: just the document shell. AppShell (sidebar nav) is
 * applied by app/(dashboard)/layout.jsx instead of here, so /login can
 * render as a bare, unauthenticated page without the dashboard chrome
 * around it.
 */
export default function RootLayout({ children }) {
  return (
    <html lang="en" className="dark">
      <body>{children}</body>
    </html>
  );
}
