// A client of the admin API that behaves like a browser tab: it keeps the
// cookies it is given and sends the CSRF token of its session.
const BASE = "/admin/v1";

export class Client {
  constructor(origin, saved) {
    this.origin = origin;
    this.cookies = new Map(Object.entries(saved?.cookies ?? {}));
    this.csrf = saved?.csrf ?? "";
  }

  save() {
    return { cookies: Object.fromEntries(this.cookies), csrf: this.csrf };
  }

  /**
   * Sends a request. `path` is relative to the API root, "/healthz" included.
   * Options: query, body (sent as JSON), headers, and csrf: false to leave
   * the token out, cookies: false to send none.
   */
  async request(method, path, options = {}) {
    const url = new URL(this.origin + BASE + path);
    for (const [k, v] of Object.entries(options.query ?? {})) if (v !== undefined && v !== null) url.searchParams.set(k, String(v));
    const headers = { Accept: "application/json", ...options.headers };
    if (options.body !== undefined) headers["Content-Type"] = "application/json";
    if (options.cookies !== false && this.cookies.size > 0) headers.Cookie = [...this.cookies].map(([k, v]) => `${k}=${v}`).join("; ");
    // A token given by the caller is sent as it is, so a test can send a wrong one.
    if (method !== "GET" && options.csrf !== false && this.csrf && headers["X-CSRF-Token"] === undefined) headers["X-CSRF-Token"] = this.csrf;
    const response = await fetch(url, { method, headers, body: options.body === undefined ? undefined : JSON.stringify(options.body), redirect: "manual" });
    for (const line of response.headers.getSetCookie()) {
      const [pair, ...attributes] = line.split(";");
      const at = pair.indexOf("=");
      const name = pair.slice(0, at).trim();
      const value = pair.slice(at + 1).trim();
      const expired = value === "" || attributes.some((a) => /^\s*max-age=(0|-\d+)\s*$/i.test(a)) || attributes.some((a) => /^\s*expires=/i.test(a) && new Date(a.split("=")[1]) < new Date());
      if (expired) this.cookies.delete(name);
      else this.cookies.set(name, value);
    }
    const text = await response.text();
    const type = response.headers.get("content-type") ?? "";
    let body = text;
    if (type.includes("application/json")) body = text === "" ? undefined : JSON.parse(text);
    else if (text === "") body = undefined;
    if (body && typeof body === "object" && typeof body.csrf_token === "string") this.csrf = body.csrf_token;
    if (body && typeof body === "object" && body.session && typeof body.session.csrf_token === "string") this.csrf = body.session.csrf_token;
    return { status: response.status, body, type, setCookies: response.headers.getSetCookie() };
  }
}
