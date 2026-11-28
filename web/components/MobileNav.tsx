"use client";

import { Menu } from "lucide-react";
import { useState } from "react";
import { Button } from "@/components/ui/Button";
import { Dialog, DialogContent, DialogTrigger } from "@/components/ui/Dialog";
import type { Theme } from "@/lib/theme";
import { NavLinks } from "./NavLinks";
import { ThemeToggle } from "./ThemeToggle";

// The sidebar's replacement below 768px: a menu button that opens the same links in a drawer.
export function MobileNav({ owner = false, theme }: { owner?: boolean; theme?: Theme }) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button size="sm" className="md:hidden" aria-label="Open menu">
          <Menu className="size-4" aria-hidden="true" />
        </Button>
      </DialogTrigger>
      <DialogContent title="Kerdos" description="Main navigation" side="left">
        <nav aria-label="Main">
          <NavLinks owner={owner} onNavigate={() => setOpen(false)} />
        </nav>
        <ThemeToggle serverTheme={theme} className="mt-4" />
      </DialogContent>
    </Dialog>
  );
}
