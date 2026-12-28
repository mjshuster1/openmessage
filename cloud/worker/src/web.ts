import { isAllowedEmail } from "./auth";
import type { Env } from "./env";
import { originHeaders } from "./origin";
import { baseHeaders, cookie, isAccess, json, owner, plain, startLogin, verify } from "./reconnect";

/**
 * The owner's own messaging page: OpenMessage's web UI, served at this
 * Worker's root so it works from any computer. Unlike the MCP connector it
 * can send, because a person is at the keyboard. The connector can't reach it:
 * an MCP token is no use here, only the browser cookie is. (An agent driving a
 * browser that is signed in here could send, as it could on any site.)
 *
 *   GET /            the page (Google sign-in first, or Access)
 *   GET /signout     ends this browser's session
 *   /api/...         the calls the page makes, by the list below
 *
 * Off unless WEB_UI = "on" and RECONNECT_SECRET (32+ characters) is set; the
 * sign-in is the Reconnect page's, so it needs no new Google redirect URI.
 *
 * - The session is a signed 30-day cookie of its own. It doesn't open the
 *   Reconnect or spam pages. The email is checked again on every request;
 *   changing RECONNECT_SECRET signs out every browser.
 * - Other Workers on the same account subdomain count as "same site", so
 *   SameSite alone doesn't keep them out: writes need this page's exact
 *   Origin, and reads a same-origin Sec-Fetch-Site. The __Host- prefix stops
 *   them from planting a cookie here.
 * - API is an allowlist. Left out on purpose: /api/auth/* (hands out the
 *   control token's cookie), unpairing, WhatsApp and Signal setup, and
 *   anything the page doesn't use.
 */
export const WEB_COOKIE = "__Host-om_web";
export const WEB_SESSION_TTL_S = 30 * 24 * 60 * 60;
const ORIGIN_BASE = "http://127.0.0.1:7007";
const DOWN = "Your server isn't answering. Try again in a few minutes.";
/** The server may have acted before the connection dropped, and a second try could text someone twice. */
const UNSURE = "The connection dropped. It may have gone through, so check the conversation before trying again.";

/** sw.js is not here: its cache would also keep copies of /reconnect and /authorize. */
const STATIC = /^\/(manifest\.webmanifest|favicon\.svg|platform-[a-z]+\.svg|pwa-icon-[a-z0-9-]+\.png)$/;

const ID = "[^/]+";
const API: readonly (readonly [methods: string, path: RegExp])[] = (
  [
    ["GET", "events|status|diagnostics|backfill/status|whatsapp/status|signal/status"],
    ["GET", "conversations|contacts|search|avatar|link-preview|link-preview-image|drafts"],
    ["GET", "gifs|gifs/trending|gifs/preview"],
    ["GET", `media/${ID}|v1/messages/${ID}/attachments/${ID}`],
    ["GET", `conversations/${ID}/(messages|messages-around|search)`],
    ["POST", `conversations/move|conversations/${ID}/(favorite|notification-mode|tab)`],
    ["GET POST", "tabs|schedule"],
    ["POST DELETE", `tabs/${ID}`],
    ["DELETE", `drafts/${ID}|schedule/${ID}`],
    ["GET", `people|people/${ID}`],
    ["POST", `people/${ID}/(tags|reach-out|summary)`],
    ["POST", "send|send-media|send-gif|schedule-media|drafts/send|react|new-conversation|mark-read"],
    ["POST", "google/reconnect|backfill"],
    ["GET", "v1/outbox"],
    ["POST", `v1/outbox/(messages|media)|v1/outbox/${ID}/(cancel|repair|send-again)`],
  ] as const
).map(([methods, path]) => [methods, new RegExp(`^/api/(?:${path})$`)] as const);

const REQUEST_HEADERS = ["Accept", "Content-Type", "Content-Length", "If-None-Match", "Range"];
const RESPONSE_HEADERS = [
  "Accept-Ranges",
  "Cache-Control",
  "Content-Disposition",
  "Content-Length",
  "Content-Range",
  "Content-Security-Policy",
  "Content-Type",
  "Cross-Origin-Resource-Policy",
  "ETag",
  "Referrer-Policy",
  "Retry-After",
  "X-Content-SHA256",
  "X-Content-Type-Options",
];

export const webEnabled = (env: Pick<Env, "WEB_UI">) => (env.WEB_UI ?? "").trim().toLowerCase() === "on";

export const isWebPath = (path: string) =>
  path === "/" || path === "/signout" || path === "/sw.js" || path.startsWith("/api/") || STATIC.test(path);

/** GET, or the HEAD the page uses to ask why a picture didn't load. */
const isRead = (method: string) => method === "GET" || method === "HEAD";

export function apiAllowed(method: string, path: string): boolean {
  let decoded: string;
  try {
    decoded = decodeURIComponent(path);
  } catch {
    return false;
  }
  // The server decodes %2F, so check for dot segments as it will see them.
  if (decoded.split("/").some((part) => part === "." || part === "..") || decoded.includes("//")) return false;
  return API.some(([methods, pattern]) => methods.split(" ").includes(isRead(method) ? "GET" : method) && pattern.test(path));
}

async function signedIn(request: Request, env: Env): Promise<boolean> {
  if (isAccess(env)) return (await owner(request, env)) !== null;
  const claims = await verify(env, cookie(request, WEB_COOKIE), "web");
  return !!claims?.e && isAllowedEmail(claims.e, env);
}

/** True when the request comes from this page, not from another site using the owner's cookie. */
function fromThisPage(request: Request, env: Env): boolean {
  const own = new URL(env.PUBLIC_URL).origin;
  if (!isRead(request.method)) return request.headers.get("Origin") === own;
  const site = request.headers.get("Sec-Fetch-Site");
  return site === null || site === "same-origin" || site === "none";
}

/** Sends a request to OpenMessage with only the headers it needs, or null if it can't be reached. */
async function forward(request: Request, env: Env, path: string, names: string[]): Promise<Response | null> {
  const headers = originHeaders(env);
  for (const name of names) {
    const value = request.headers.get(name);
    if (value !== null) headers.set(name, value);
  }
  const init: RequestInit & { duplex?: "half" } = { method: request.method, headers, redirect: "manual", signal: request.signal };
  if (!isRead(request.method) && request.body) {
    init.body = request.body;
    init.duplex = "half";
  }
  try {
    const up = await env.ORIGIN.fetch(`${ORIGIN_BASE}${path}`, init);
    // 401 would mean the Worker's own token is wrong, not the owner's sign-in; redirects are never expected.
    if (up.status === 401 || (up.status >= 300 && up.status < 400 && up.status !== 304)) {
      console.log(JSON.stringify({ web: "unexpected upstream status", status: up.status }));
      await up.body?.cancel();
      return null;
    }
    return up;
  } catch {
    return null;
  }
}

function replyHeaders(up: Response): Headers {
  const h = new Headers({ "X-Robots-Tag": "noindex", "X-Frame-Options": "DENY" });
  for (const name of RESPONSE_HEADERS) {
    const value = up.headers.get(name);
    if (value !== null) h.set(name, value);
  }
  if (!h.has("Cache-Control")) h.set("Cache-Control", "no-store");
  return h;
}

/**
 * Three edits to the server's page. It gets a sign-out link. Its "authorize this browser" box, shown
 * when a call gets a 401, asks for a token file on the server; here a 401
 * means the sign-in ended. And browsers fetch a manifest without cookies
 * unless told otherwise.
 */
export function adaptPage(html: string): string {
  return html
    .replace(/(<h2 id="auth-overlay-title">)[^<]*/, "$1Please sign in again")
    .replace(
      /(<div class="auth-body">)[\s\S]*?<\/form>[\s\S]*?(<\/div>)/,
      '$1\n      <p>Your sign-in on this browser has ended. <a href="/">Sign&nbsp;in&nbsp;again</a></p>\n    $2',
    )
    .replace(
      '<div class="conversation-list" id="conversation-list"></div>',
      '$&\n    <a href="/signout" style="flex:none;padding:10px 20px;font-size:13px;color:inherit;opacity:.7">Sign&nbsp;out</a>',
    )
    .replace('<link rel="manifest" ', '<link rel="manifest" crossorigin="use-credentials" ');
}

export async function handleWeb(request: Request, env: Env): Promise<Response> {
  const { pathname, search } = new URL(request.url);
  const isApi = pathname.startsWith("/api/");
  if ((env.RECONNECT_SECRET ?? "").trim().length < 32 || pathname === "/sw.js") return plain("Not found", 404);
  if (!isApi && request.method !== "GET") return plain("Method not allowed", 405);

  if (pathname === "/signout") {
    if (isAccess(env)) return plain("Not found", 404);
    return new Response("You're signed out on this browser.", {
      headers: {
        ...baseHeaders("text/plain; charset=utf-8"),
        "Set-Cookie": `${WEB_COOKIE}=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax`,
        // Saved pictures and unsent messages go too, for a computer that isn't the owner's.
        "Clear-Site-Data": '"cache", "storage"',
      },
    });
  }

  if (!(await signedIn(request, env))) {
    if (pathname === "/" && !isAccess(env)) return startLogin(env, "web");
    return isApi ? json({ error: "sign in again" }, 401) : plain("Forbidden", 403);
  }

  if (isApi) {
    if (!fromThisPage(request, env)) return json({ error: "forbidden" }, 403);
    if (!apiAllowed(request.method, pathname)) return json({ error: "That isn't available on this page." }, 403);
    const up = await forward(request, env, pathname + search, REQUEST_HEADERS);
    if (!up) return json({ error: isRead(request.method) ? DOWN : UNSURE }, 502);
    return new Response(up.body, { status: up.status, headers: replyHeaders(up) });
  }

  const up = await forward(request, env, pathname, ["Accept"]);
  if (!up) return plain(DOWN, 502);
  const headers = replyHeaders(up);
  if (pathname !== "/" || !up.ok) return new Response(up.body, { status: up.status, headers });
  headers.delete("Content-Length");
  headers.delete("ETag");
  headers.set("Cache-Control", "no-store");
  // The server's no-referrer can make a browser send "Origin: null" on the page's own writes.
  headers.set("Referrer-Policy", "same-origin");
  return new Response(adaptPage(await up.text()), { status: 200, headers });
}
