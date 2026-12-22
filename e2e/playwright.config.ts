import { defineConfig } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const port = process.env.TRIAGEDECK_E2E_PORT || "18095";
const baseURL = `http://127.0.0.1:${port}`;
const runId = `${process.pid}-${Date.now()}`;
const tmpDb = path.join(os.tmpdir(), `triagedeck-e2e-${runId}.db`);
const tmpCfg = path.join(os.tmpdir(), `triagedeck-e2e-${runId}.yaml`);
const tmpEnv = path.join(os.tmpdir(), `triagedeck-e2e-${runId}.env`);

function resolveGoBin(): string {
  if (process.env.GO_BIN) return process.env.GO_BIN;
  if (process.platform === "win32") {
    const standard = "C:\\Program Files\\Go\\bin\\go.exe";
    if (fs.existsSync(standard)) return `"${standard}"`;
  }
  return "go";
}

const goBin = resolveGoBin();

export default defineConfig({
  testDir: "./tests",
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [["list"]],
  use: {
    baseURL,
    trace: "retain-on-failure",
  },
  webServer: {
    command: `${goBin} run ./cmd/triagedeck --demo --addr 127.0.0.1:${port} --db "${tmpDb}" --config "${tmpCfg}" --env "${tmpEnv}"`,
    cwd: path.resolve(__dirname, ".."),
    url: `${baseURL}/api/health`,
    reuseExistingServer: false,
    timeout: 60_000,
  },
});
