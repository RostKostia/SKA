import type { ReactNode } from "react";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { googleButton } from "@/lib/account";

// The card every sign-in screen sits in: the brand, a title and a short line under it.
export function AuthCard({ title, description, children }: { title: string; description?: ReactNode; children: ReactNode }) {
  return (
    <Card className="reveal grid w-full max-w-sm gap-6 p-8">
      <div className="flex items-center gap-2 text-lg font-semibold tracking-tight">
        <span aria-hidden="true" className="grid size-8 place-items-center rounded-md bg-accent text-accent-foreground">κ</span>
        Kerdos
      </div>
      <div className="grid gap-2">
        <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
        {description ? <p className="text-muted">{description}</p> : null}
      </div>
      {children}
    </Card>
  );
}

export function AuthCardFallback() {
  return <Card className="h-96 w-full max-w-sm animate-pulse" aria-busy="true" />;
}

// "or with your email" between the Google button and the form.
export function OrDivider({ children }: { children: ReactNode }) {
  return (
    <div className="flex items-center gap-3 text-xs text-muted">
      <span className="h-px flex-1 bg-border" />
      {children}
      <span className="h-px flex-1 bg-border" />
    </div>
  );
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    <label className="grid gap-1.5 text-sm font-medium">
      {label}
      {children}
      {hint ? <span className="text-xs font-normal text-muted">{hint}</span> : null}
    </label>
  );
}

// "Continue with Google", with the divider under it. Not configured: disabled with a hint in
// development, left out in production (lib/account.ts googleButton).
export function GoogleSignIn({
  configured,
  action,
  divider,
  children,
}: {
  configured: boolean;
  action: (data: FormData) => void | Promise<void>;
  divider: string;
  children?: ReactNode;
}) {
  const mode = googleButton(configured, process.env.NODE_ENV);
  if (mode === "hidden") return null;
  return (
    <>
      <form action={action} className="grid gap-2">
        {children}
        <Button type="submit" disabled={mode === "disabled"}>Continue with Google</Button>
        {mode === "disabled" ? (
          <p className="text-xs text-muted">
            Google sign-in is off: set <code>GOOGLE_CLIENT_ID</code>, <code>GOOGLE_CLIENT_SECRET</code> and <code>GOOGLE_REDIRECT_URI</code> on the backend (see docs/google-signin.md).
          </p>
        ) : null}
      </form>
      <OrDivider>{divider}</OrDivider>
    </>
  );
}
