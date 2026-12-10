import type { Env } from "./env";

/**
 * Headers for a request to OpenMessage on the VM, with its control token when
 * the CONTROL_TOKEN secret is set (setup-connector.sh copies it from the VM).
 * The VM refuses tokenless calls once stricter access is on (upstream #261,
 * om-control-auth enforce); until then the token is accepted either way. The
 * caller's own Authorization header never reaches the VM: only this one does.
 */
export function originHeaders(env: Env, init: Record<string, string> | Headers = {}): Headers {
  const headers = new Headers(init);
  const token = (env.CONTROL_TOKEN ?? "").trim();
  if (token) headers.set("Authorization", `Bearer ${token}`);
  return headers;
}
