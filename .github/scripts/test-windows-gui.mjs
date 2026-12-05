import { spawn } from "node:child_process";
import { resolve } from "node:path";
import { createInterface } from "node:readline";

const app = spawn(resolve("release/AWS_PING_TEST_GUI_windows_x64.exe"), [], {
  stdio: ["ignore", "inherit", "pipe"],
});
const logs = createInterface({ input: app.stderr });
let timeout;
try {
  await new Promise((ready, reject) => {
    timeout = setTimeout(() => reject(new Error("The Wails frontend did not report readiness.")), 30_000);
    app.once("error", reject);
    app.once("exit", (code) => reject(new Error(`AWS Ping Test exited before readiness (code ${code}).`)));
    logs.on("line", (line) => {
      console.error(line);
      if (line.endsWith("Wails GUI ready")) ready();
    });
  });
  console.log("The Windows WebView initialized its controls through the Go bridge.");
} finally {
  clearTimeout(timeout);
  logs.close();
  app.kill();
}
