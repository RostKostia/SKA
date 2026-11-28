"use client";

import { useEffect } from "react";

// Brings the element with this id into view when the URL's #hash names it. A link like
// /account#google-sheets needs this: the page streams in after navigation, so the browser's own
// jump to the anchor happens before the element exists.
export function ScrollToHash({ id }: { id: string }) {
  useEffect(() => {
    if (window.location.hash === `#${id}`) document.getElementById(id)?.scrollIntoView({ block: "start" });
  }, [id]);
  return null;
}
