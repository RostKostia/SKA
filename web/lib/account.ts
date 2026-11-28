// Up to two upper-case initials for an avatar; "?" when the name is empty.
export function initials(name: string): string {
  const letters = name
    .trim()
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((word) => word[0].toUpperCase());
  return letters.length ? letters.join("") : "?";
}

// The backend's roles in the words the UI uses: the owner is "admin", everyone invited is "user".
export function roleLabel(role: string): string {
  return role === "admin" ? "Owner" : "Member";
}

// What the "Continue with Google" button does on a server: it works when Google is set up; when it
// isn't it is shown disabled with a hint while developing, and not shown at all in production.
export function googleButton(configured: boolean, nodeEnv: string | undefined): "enabled" | "disabled" | "hidden" {
  if (configured) return "enabled";
  return nodeEnv === "production" ? "hidden" : "disabled";
}
