import type { Metadata } from "next";
import { Header } from "./Header";
import "./globals.css";

export const metadata: Metadata = {
  title: "MC Rota",
  description: "Arkadaşlarınla sırayla host olduğun ücretsiz modlu Minecraft sunucusu.",
};

export default function RootLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  return (
    <html lang="tr">
      <body>
        <Header />
        <main>{children}</main>
      </body>
    </html>
  );
}
