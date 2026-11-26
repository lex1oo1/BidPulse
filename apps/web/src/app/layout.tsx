import type { Metadata } from "next";
import { headers } from "next/headers";
import "./globals.css";
import { AuthProvider } from "@/context/AuthContext";
import { NotificationProvider } from "@/context/NotificationContext";
import { Navbar } from "@/components/Navbar";
import { ToastStack } from "@/components/ToastStack";

export const dynamic = "force-dynamic";

export const metadata: Metadata = {
  title: "BidPulse — Real-Time Auction Platform",
  description: "Production real-time English auction platform with escrow and OTP streaming.",
};

export default async function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  // Read nonce header so Next.js injects it on internal framework scripts under strict CSP.
  await headers();

  return (
    <html lang="en">
      <body>
        <AuthProvider>
          <NotificationProvider>
            <Navbar />
            <main className="bp-container">{children}</main>
            <ToastStack />
          </NotificationProvider>
        </AuthProvider>
      </body>
    </html>
  );
}
