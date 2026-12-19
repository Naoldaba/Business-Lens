import type { Metadata } from "next";
import "./globals.css";

export const metadata: Metadata = {
  title: "Business Lens",
  description: "Your AI analyst for understanding the business.",
};

export default function RootLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  return (
    <html lang="en">
      <body>{children}</body>
    </html>
  );
}
