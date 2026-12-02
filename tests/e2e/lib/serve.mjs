// Serves the built console and passes /admin/v1 on to the API, the way the
// reverse proxy does in a deployment: one origin for pages and API.
import { createReadStream, existsSync, statSync } from "node:fs";
import http from "node:http";
import { extname, join, normalize, resolve } from "node:path";

const [dist, api, port] = process.argv.slice(2);
const root = resolve(dist);
const types = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".json": "application/json", ".ico": "image/x-icon" };

http
  .createServer((req, res) => {
    const url = new URL(req.url, "http://console");
    if (url.pathname.startsWith("/admin/v1")) {
      const upstream = http.request(api + req.url, { method: req.method, headers: { ...req.headers, host: new URL(api).host } }, (answer) => {
        res.writeHead(answer.statusCode, answer.headers);
        answer.pipe(res);
      });
      upstream.on("error", () => {
        res.writeHead(502).end();
      });
      req.pipe(upstream);
      return;
    }
    let file = normalize(join(root, decodeURIComponent(url.pathname)));
    // Anything that is not a file of the build is a page of the console.
    if (!file.startsWith(root) || !existsSync(file) || statSync(file).isDirectory()) file = join(root, "index.html");
    res.writeHead(200, { "Content-Type": types[extname(file)] ?? "application/octet-stream" });
    createReadStream(file).pipe(res);
  })
  .listen(Number(port), "127.0.0.1");
