import { afterEach, describe, expect, it, vi } from "vitest";
import worker from "../src/index";
import { sign } from "../src/reconnect";
import { WEB_COOKIE, adaptPage, apiAllowed } from "../src/web";
import real from "../../../internal/web/static/index.html?raw";
import { ALLOWED, PUBLIC_URL, jsonReply, makeEnv } from "./helpers";
import type { Env } from "../src/env";

const ctx = { waitUntil() {}, passThroughOnException() {} } as unknown as ExecutionContext;
const later = () => Math.floor(Date.now() / 1000) + 600;

function setup(respond: () => Response = () => jsonReply({ ok: 1 }), overrides: Partial<Env> = {}) {
  const calls: { url: string; init: RequestInit }[] = [];
  const ORIGIN = { fetch: async (url: string, init: RequestInit) => (calls.push({ url, init }), respond()) } as unknown as Fetcher;
  const env = makeEnv({ RECONNECT_SECRET: "s".repeat(40), WEB_UI: "on", CONTROL_TOKEN: "tok", ORIGIN, ...overrides });
  const go = (path: string, init: RequestInit = {}) => worker.fetch(new Request(`${PUBLIC_URL}${path}`, init), env, ctx);
  return { calls, env, go };
}
const cookieFor = async (env: Env, email = ALLOWED, x = later()) => `${WEB_COOKIE}=${await sign(env, { p: "web", e: email, x })}`;

afterEach(() => vi.unstubAllGlobals());

describe("web page: who gets in", () => {
  it("is off unless WEB_UI is on and the secret is set", async () => {
    for (const o of [{ WEB_UI: undefined }, { WEB_UI: "off" }, { RECONNECT_SECRET: "short" }] as Partial<Env>[]) {
      const { go, calls } = setup(undefined, o);
      expect((await go("/")).status).toBe(404);
      expect((await go("/api/conversations")).status).toBe(404);
      expect(calls).toHaveLength(0);
    }
  });

  it("signs the owner in with a __Host- cookie, without naming them to strangers", async () => {
    const { go } = setup();
    const start = await go("/");
    const loc = new URL(start.headers.get("Location")!);
    expect(loc.origin).toBe("https://accounts.google.com");
    expect(loc.href).not.toContain("owner");
    expect(loc.searchParams.get("redirect_uri")).toBe(`${PUBLIC_URL}/reconnect/callback`);
    const login = start.headers.get("Set-Cookie")!.split(";")[0]!;
    for (const [email, want] of [[ALLOWED, 302], ["someone@else.com", 403]] as const) {
      vi.stubGlobal("fetch", async (url: string) => (url.includes("token") ? jsonReply({ access_token: "a" }) : jsonReply({ email, email_verified: true })));
      const res = await go(`/reconnect/callback?state=${loc.searchParams.get("state")}&code=c`, { headers: { Cookie: login } });
      expect(res.status).toBe(want);
      const set = res.headers.get("Set-Cookie") ?? "";
      if (want === 302) {
        expect(res.headers.get("Location")).toBe(`${PUBLIC_URL}/`);
        expect(set).toMatch(/__Host-om_web=[^;]+; Path=\/; Max-Age=2592000; HttpOnly; Secure; SameSite=Lax/);
        expect(set).not.toContain("om_rc=");
      } else expect(set).toBe("");
    }
  });

  it("refuses missing, expired, forged, other-person and other-purpose sessions, and MCP tokens", async () => {
    const { go, env, calls } = setup();
    const other = makeEnv({ RECONNECT_SECRET: "o".repeat(40) });
    const bad = [
      {},
      { Cookie: await cookieFor(env, ALLOWED, 1) },
      { Cookie: await cookieFor(other) },
      { Cookie: await cookieFor(env, "x@y.com") },
      { Cookie: `${WEB_COOKIE}=${await sign(env, { p: "session", e: ALLOWED, x: later() })}` },
      { Cookie: `om_rc=${await sign(env, { p: "session", e: ALLOWED, x: later() })}` },
      { Authorization: "Bearer some-mcp-token" },
    ];
    for (const headers of bad as Record<string, string>[]) {
      expect((await go("/api/conversations", { headers })).status).toBe(401);
      expect((await go("/", { headers })).status).toBe(302);
      expect((await go("/api/send", { method: "POST", body: "{}", headers: { ...headers, Origin: PUBLIC_URL } })).status).toBe(401);
    }
    expect(calls).toHaveLength(0);
  });

  it("doesn't open the Reconnect page", async () => {
    const { go, env } = setup();
    expect((await go("/reconnect", { headers: { Cookie: await cookieFor(env) } })).status).toBe(302);
  });
});

describe("web page: calls to the server", () => {
  it("forwards a send with the control token and without cookie, origin or bearer", async () => {
    const { go, env, calls } = setup();
    const res = await go("/api/send?x=1", {
      method: "POST",
      body: '{"message":"hi"}',
      headers: { Cookie: await cookieFor(env), Origin: PUBLIC_URL, Referer: `${PUBLIC_URL}/`, Authorization: "Bearer mine", "Content-Type": "application/json" },
    });
    expect(res.status).toBe(200);
    expect(calls[0]!.url).toBe("http://127.0.0.1:7007/api/send?x=1");
    expect(await new Response(calls[0]!.init.body).text()).toBe('{"message":"hi"}');
    const h = calls[0]!.init.headers as Headers;
    expect(h.get("Authorization")).toBe("Bearer tok");
    for (const name of ["Cookie", "Origin", "Referer"]) expect(h.get(name)).toBeNull();
  });

  it("refuses requests another site makes with the owner's cookie", async () => {
    const { go, env, calls } = setup();
    const Cookie = await cookieFor(env);
    for (const Origin of [undefined, "null", "https://evil.example", "https://other.connector.test"]) {
      const res = await go("/api/send", { method: "POST", body: "{}", headers: { Cookie, ...(Origin ? { Origin } : {}) } });
      expect(res.status).toBe(403);
    }
    for (const site of ["same-site", "cross-site"]) {
      expect((await go("/api/conversations", { headers: { Cookie, "Sec-Fetch-Site": site } })).status).toBe(403);
    }
    expect(calls).toHaveLength(0);
  });

  it("passes safe headers back, never cookies", async () => {
    const { go, env } = setup(() => new Response("x", { headers: { "Set-Cookie": "om_control=tok", "Content-Type": "image/png", "Content-Security-Policy": "sandbox", "X-Other": "1" } }));
    const res = await go("/api/media/m1", { headers: { Cookie: await cookieFor(env) } });
    expect(res.headers.get("Set-Cookie")).toBeNull();
    expect(res.headers.get("X-Other")).toBeNull();
    expect(res.headers.get("Content-Security-Policy")).toBe("sandbox");
  });

  it("streams live updates instead of waiting for the end", async () => {
    const body = new ReadableStream({ start: (c) => c.enqueue(new TextEncoder().encode("event: status\n\n")) });
    const { go, env } = setup(() => new Response(body, { headers: { "Content-Type": "text/event-stream" } }));
    const res = await go("/api/events", { headers: { Cookie: await cookieFor(env) } });
    const first = await res.body!.getReader().read();
    expect(new TextDecoder().decode(first.value)).toContain("status");
  });

  it("turns an upstream 401, redirect or failure into a plain 502", async () => {
    for (const respond of [
      () => new Response("", { status: 401 }),
      () => new Response(null, { status: 301, headers: { Location: "/api/auth/bootstrap-link" } }),
      () => { throw new Error("down"); },
    ]) {
      const { go, env } = setup(respond);
      expect((await go("/api/status", { headers: { Cookie: await cookieFor(env) } })).status).toBe(502);
    }
  });

  it("says a failed send may have gone through, and lets the page check a picture with HEAD", async () => {
    const { go, env } = setup(() => { throw new Error("dropped"); });
    const Cookie = await cookieFor(env);
    const res = await go("/api/send", { method: "POST", body: "{}", headers: { Cookie, Origin: PUBLIC_URL } });
    expect(((await res.json()) as { error: string }).error).toContain("may have gone through");
    const ok = setup();
    expect((await ok.go("/api/media/m1", { method: "HEAD", headers: { Cookie } })).status).toBe(200);
    expect(apiAllowed("HEAD", "/api/send")).toBe(false);
  });

  it("allows what the page calls and nothing sensitive", () => {
    for (const [m, p] of [
      ["GET", "conversations"], ["GET", "conversations/a%2Fb/messages"], ["POST", "send"], ["POST", "send-media"], ["POST", "react"],
      ["DELETE", "drafts/d1"], ["GET", "events"], ["POST", "tabs/t"], ["GET", "media/v2msg%3Ax%3A1"],
    ] as const) expect(apiAllowed(m, `/api/${p}`), `${m} ${p}`).toBe(true);
    for (const [m, p] of [
      ["POST", "auth/bootstrap-link"], ["POST", "unpair"], ["POST", "whatsapp/connect"], ["POST", "signal/unpair"], ["GET", "send"],
      ["GET", "story/x"], ["PUT", "v1/messages/x/attachments/0"], ["GET", "conversations/%2E%2E/messages"],
      ["GET", "media/..%2Fauth%2Fbootstrap-link"], ["GET", "media/%"], ["GET", "conversations/a/b/messages"],
    ] as const) expect(apiAllowed(m, `/api/${p}`), `${m} ${p}`).toBe(false);
  });
});

describe("web page: the page itself", () => {
  it("replaces the token box and leaves the script, whose hash the page pins, alone", () => {
    const out = adaptPage(real);
    expect(out).toContain("Your sign-in on this browser has ended.");
    expect(out).not.toContain('action="/auth/login"');
    expect(out).toContain('rel="manifest" crossorigin="use-credentials"');
    const script = (s: string) => s.slice(s.indexOf("<script"), s.lastIndexOf("</script>"));
    expect(script(out)).toBe(script(real));
    expect(out.length).toBeGreaterThan(real.length - 1500);
  });

  it("covers every API path the page's script names, except the ones left out on purpose", () => {
    const left = /^\/api\/(whatsapp|signal)\//;
    const paths = [...new Set([...real.matchAll(/['"`](\/api\/[^'"`?]+)/g)].map((m) => m[1]!.replace(/\/\$\{[^}]*\}?/g, "/x").replace(/\$\{.*/, "")))];
    expect(paths.length).toBeGreaterThan(30);
    const missing = paths.filter((p) => p !== "/api/" && !left.test(p) && !["GET", "POST", "DELETE"].some((m) => apiAllowed(m, p)));
    expect(missing).toEqual([]);
  });

  it("serves it uncached, never the service worker", async () => {
    const { go, env } = setup(() => new Response(real, { headers: { "Content-Type": "text/html", "Cache-Control": "max-age=99" } }));
    const Cookie = await cookieFor(env);
    const res = await go("/", { headers: { Cookie } });
    expect(res.status).toBe(200);
    expect(res.headers.get("Cache-Control")).toBe("no-store");
    expect(res.headers.get("Referrer-Policy")).toBe("same-origin");
    expect(await res.text()).toContain('href="/signout"');
    expect((await go("/sw.js", { headers: { Cookie } })).status).toBe(404);
  });

  it("signs out", async () => {
    const res = await setup().go("/signout");
    expect(res.headers.get("Set-Cookie")).toContain(`${WEB_COOKIE}=; Path=/; Max-Age=0`);
    expect(res.headers.get("Clear-Site-Data")).toBe('"cache", "storage"');
  });
});
