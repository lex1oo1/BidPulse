import { cookies } from "next/headers";
import { buildSafeCoreUrl } from "@/lib/bff";
import type { SessionUser, UserRole } from "@/lib/contracts";

const SESSION_COOKIE_NAME = "__Host-bidpulse_session";
const ALLOWED_ROLES = new Set<UserRole>(["bidder", "admin", "bot"]);

export async function getServerSession(): Promise<SessionUser | null> {
  const cookieStore = await cookies();
  const sessionCookie = cookieStore.get(SESSION_COOKIE_NAME);
  if (!sessionCookie?.value) {
    return null;
  }

  const targetUrl = buildSafeCoreUrl("/api/v1/auth/me", "");
  if (!targetUrl) {
    return null;
  }

  try {
    const resp = await fetch(targetUrl, {
      method: "GET",
      headers: {
        Cookie: `${SESSION_COOKIE_NAME}=${sessionCookie.value}`,
      },
      cache: "no-store",
      signal: AbortSignal.timeout(5_000),
    });
    if (!resp.ok) {
      return null;
    }
    const data = (await resp.json()) as Record<string, unknown>;
    if (
      typeof data.user_id !== "string" ||
      typeof data.display_name !== "string" ||
      typeof data.role !== "string" ||
      !ALLOWED_ROLES.has(data.role as UserRole)
    ) {
      return null;
    }
    return {
      user_id: data.user_id,
      display_name: data.display_name,
      role: data.role as UserRole,
    };
  } catch {
    return null;
  }
}
