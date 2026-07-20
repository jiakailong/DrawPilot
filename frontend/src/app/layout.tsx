import type { Metadata } from "next";
import "./globals.css";

export const metadata: Metadata = {
  title: "DrawPilot",
  description: "通过多智能体协作生成和迭代 Draw.io 图表",
};

import Script from "next/script";

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  return (
    <html lang="zh-CN">
      <head>
        <Script src="/env-config.js" strategy="beforeInteractive" />
      </head>
      <body className="antialiased">
        {children}
      </body>
    </html>
  );
}
