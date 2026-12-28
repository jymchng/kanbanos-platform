// Starts what the everyday smoke test needs: a migrated throwaway database, the
// server, the worker, and the built web app behind one address. Nothing here
// talks to a running deployment; the database is named by the caller.
import { execFileSync, spawn } from "node:child_process";
import { createReadStream, existsSync, mkdtempSync, rmSync, statSync } from "node:fs";
import http from "node:http";
import net from "node:net";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = fileURLToPath(new URL("..", import.meta.url));
const repo = path.dirname(path.resolve(web));
const types = { ".js": "text/javascript", ".css": "text/css", ".html": "text/html", ".svg": "image/svg+xml", ".woff2": "font/woff2" };

function databaseUrl() {
  const raw = process.env.DATABASE_URL;
  if (!raw) throw new Error("Set DATABASE_URL to a throwaway database; the test writes to it.");
  // The same rule as tests/testdb: this name is the deployed database.
  if (new URL(raw).pathname === "/kanbanos" && process.env.KANBANOS_ALLOW_DEPLOYED_DB !== "1") {
    throw new Error("DATABASE_URL names the deployed database. Create a throwaway one, for example `createdb smoke`.");
  }
  return raw;
}

function freePort() {
  return new Promise((resolve) => {
    const probe = net.createServer().listen(0, "127.0.0.1", () => {
      const { port } = probe.address();
      probe.close(() => resolve(port));
    });
  });
}

/** The built app, with /api and its WebSocket passed on to the server. */
function serveApp(dist, apiPort) {
  const server = http.createServer((request, response) => {
    if (request.url.startsWith("/api")) {
      const upstream = http.request(
        { host: "127.0.0.1", port: apiPort, path: request.url, method: request.method, headers: request.headers },
        (answer) => {
          response.writeHead(answer.statusCode, answer.headers);
          answer.pipe(response);
        },
      );
      upstream.on("error", () => response.writeHead(502).end());
      request.pipe(upstream);
      return;
    }
    let file = path.join(dist, path.normalize(new URL(request.url, "http://localhost").pathname));
    if (!file.startsWith(dist) || !existsSync(file) || statSync(file).isDirectory()) file = path.join(dist, "index.html");
    response.writeHead(200, { "Content-Type": types[path.extname(file)] ?? "application/octet-stream" });
    createReadStream(file).pipe(response);
  });
  server.on("upgrade", (request, socket, head) => {
    const upstream = net.connect(apiPort, "127.0.0.1", () => {
      const headers = Object.entries(request.headers).map(([name, value]) => `${name}: ${value}\r\n`).join("");
      upstream.write(`${request.method} ${request.url} HTTP/1.1\r\n${headers}\r\n`);
      upstream.write(head);
      socket.pipe(upstream).pipe(socket);
    });
    upstream.on("error", () => socket.destroy());
    socket.on("error", () => upstream.destroy());
  });
  return new Promise((resolve) => server.listen(0, "127.0.0.1", () => resolve(server)));
}

export async function startStack() {
  const database = databaseUrl();
  const dir = mkdtempSync(path.join(tmpdir(), "kanbanos-smoke-"));
  const run = (command, args, cwd = repo) => execFileSync(command, args, { cwd, stdio: ["ignore", "ignore", "inherit"] });
  let api;
  let worker;
  let app;
  const stop = () => {
    app?.closeAllConnections();
    app?.close();
    api?.kill();
    worker?.kill();
    rmSync(dir, { recursive: true, force: true });
  };
  try {
    run("go", ["build", "-o", dir, "./cmd/server", "./cmd/worker", "./cmd/migrate"]);
    run(path.join(dir, "migrate"), ["-database", database, "up"]);
    const dist = process.env.SMOKE_DIST ? path.resolve(process.env.SMOKE_DIST) : path.join(dir, "dist");
    if (!process.env.SMOKE_DIST) run("npx", ["vite", "build", "--outDir", dist, "--logLevel", "error"], web);

    const apiPort = await freePort();
    const options = async () => ({
      cwd: dir,
      stdio: ["ignore", "ignore", "inherit"],
      env: {
        ...process.env,
        DATABASE_URL: database,
        HTTP_ADDR: `127.0.0.1:${apiPort}`,
        METRICS_ADDR: `127.0.0.1:${await freePort()}`,
        AUTH_SECRET: "smoke-test-only-secret-0123456789abcdef",
        STORAGE_DRIVER: "local",
        STORAGE_LOCAL_DIR: path.join(dir, "attachments"),
      },
    });
    api = spawn(path.join(dir, "server"), [], await options());
    worker = spawn(path.join(dir, "worker"), [], await options());
    app = await serveApp(dist, apiPort);
    const url = `http://127.0.0.1:${app.address().port}`;
    for (let attempt = 0; ; attempt += 1) {
      const answer = await fetch(`${url}/api/v1/me`).catch(() => null);
      if (answer && answer.status !== 502) return { url, stop };
      if (api.exitCode !== null || attempt > 100) throw new Error("The server did not start.");
      await new Promise((resolve) => setTimeout(resolve, 200));
    }
  } catch (error) {
    stop();
    throw error;
  }
}
