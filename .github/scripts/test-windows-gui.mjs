import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp } from "node:fs/promises";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";

async function findPort() {
  const server = createServer();
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const { port } = server.address();
  await new Promise((done) => server.close(done));
  return port;
}

async function findPage(app, port) {
  const deadline = Date.now() + 35_000;
  while (Date.now() < deadline) {
    if (app.exitCode !== null) {
      throw new Error(`AWS Ping Test exited with code ${app.exitCode}.`);
    }
    let pages;
    try {
      const response = await fetch(`http://127.0.0.1:${port}/json/list`, {
        signal: AbortSignal.timeout(1500),
      });
      if (response.ok) pages = await response.json();
    } catch {
      // WebView2 may still be starting.
    }
    const page = pages?.find(({ type, url }) => type === "page" && url === "http://wails.localhost/");
    if (page) return page;
    await delay(400);
  }
  throw new Error("WebView2 did not load the Wails application URL.");
}

async function checkPage(url) {
  const socket = new WebSocket(url);
  try {
    await once(socket, "open", { signal: AbortSignal.timeout(5000) });
    const reply = once(socket, "message", { signal: AbortSignal.timeout(15000) });
    socket.send(JSON.stringify({
      id: 1,
      method: "Runtime.evaluate",
      params: {
        expression: `new Promise((resolve) => {
          const deadline = Date.now() + 10000;
          function check() {
            const selector = document.querySelector("select#family:enabled");
            const ready = document.title === "AWS Ping Test" && Boolean(selector);
            if (ready || Date.now() >= deadline) {
              resolve({ ready, title: document.title, status: document.querySelector("#status")?.textContent });
            } else {
              setTimeout(check, 200);
            }
          }
          check();
        })`,
        awaitPromise: true,
        returnByValue: true,
      },
    }));
    const [event] = await reply;
    const response = JSON.parse(event.data);
    const state = response.result?.result?.value;
    if (!state?.ready) {
      throw new Error(`The address-family selector was not enabled: ${JSON.stringify(state ?? response)}`);
    }
    console.log("The native Wails window loaded and its address-family selector is enabled.");
  } finally {
    socket.close();
  }
}

// Only the CI process exposes its WebView2 on a temporary loopback debugging port.
const port = await findPort();
const profile = await mkdtemp(join(tmpdir(), "aws-ping-webview-"));
const app = spawn(resolve("release/AWS_PING_TEST_GUI_windows_x64.exe"), [], {
  stdio: "inherit",
  env: {
    ...process.env,
    WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: `--remote-debugging-port=${port}`,
    WEBVIEW2_USER_DATA_FOLDER: profile,
  },
});
await once(app, "spawn");
try {
  const page = await findPage(app, port);
  await checkPage(page.webSocketDebuggerUrl);
} finally {
  app.kill();
}
