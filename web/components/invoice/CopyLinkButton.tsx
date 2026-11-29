"use client";

import { useState } from "react";
import { Button } from "@/components/ui/Button";

// Copies an invoice's pay link: the client's pay page for an invoice you issued, the "Pay this
// invoice" window for a supplier's bill. A link starting with "/" is made absolute here.
export function CopyLinkButton({ link, label = "Copy link" }: { link: string; label?: string }) {
  const [state, setState] = useState<"idle" | "copied" | "failed">("idle");
  const copy = async () => {
    const url = link.startsWith("/") ? window.location.origin + link : link;
    try {
      await navigator.clipboard.writeText(url);
      setState("copied");
    } catch {
      window.prompt("Copy this link:", url); // clipboard blocked (e.g. not https): let the user copy it
      setState("failed");
    }
    window.setTimeout(() => setState("idle"), 2000);
  };
  return (
    <Button type="button" size="sm" variant="primary" onClick={copy} title={link} aria-live="polite">
      {state === "copied" ? "Copied" : label}
    </Button>
  );
}
