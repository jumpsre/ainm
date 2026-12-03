// A forwarding proxy in front of the 3x-ui panel. The platform is given
// this proxy's address as the panel's address, so every request it makes
// to the panel passes through here and is written down, one JSON line per
// request, before it is forwarded. run.py and the tests read the record to
// show that the platform only reads from the panel.
//
// Usage: node lib/recorder.mjs <panel origin> <port> <record file>
import { appendFileSync } from "node:fs";
import http from "node:http";

const [target, port, file] = process.argv.slice(2);
const upstream = new URL(target);

const server = http.createServer((req, res) => {
  const { pathname } = new URL(req.url, "http://recorder");
  // Written before anything is forwarded: a request that fails upstream is still on the record.
  appendFileSync(file, `${JSON.stringify({ at: new Date().toISOString(), method: req.method, path: pathname, url: req.url })}\n`);
  const forward = http.request({ host: upstream.hostname, port: upstream.port, method: req.method, path: req.url, headers: { ...req.headers, host: upstream.host } }, (answer) => {
    res.writeHead(answer.statusCode ?? 502, answer.headers);
    answer.pipe(res);
  });
  forward.on("error", () => {
    if (!res.headersSent) res.writeHead(502);
    res.end();
  });
  req.pipe(forward);
});
server.listen(Number(port), "127.0.0.1", () => console.log(`[recorder] listening on 127.0.0.1:${port}, forwarding to ${upstream.origin}`));
