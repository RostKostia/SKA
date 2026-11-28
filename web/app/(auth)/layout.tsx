import type { ReactNode } from "react";
import { ThemeToggle } from "@/components/ThemeToggle";

// Sign-in and sign-up sit outside the app shell: no navigation until you're signed in.
export default function AuthLayout({ children }: { children: ReactNode }) {
  return (
    <main className="grid min-h-screen place-items-center px-4 py-10">
      <ThemeToggle className="fixed right-4 top-4" />
      {children}
    </main>
  );
}
