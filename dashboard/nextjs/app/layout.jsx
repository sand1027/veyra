import "./globals.css";
import AppShell from "@/components/AppShell";

export const metadata = {
  title: "Veyra Console",
  description: "Developer console for a locally running Veyra database.",
};

export default function RootLayout({ children }) {
  return (
    <html lang="en" className="dark">
      <body>
        <AppShell>{children}</AppShell>
      </body>
    </html>
  );
}
