import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";

export const FLAG = "AGENT_OTEL_PI";

export function statePath(env: NodeJS.ProcessEnv = process.env): string {
  return join(env.PI_CODING_AGENT_DIR ?? join(homedir(), ".pi", "agent"), "agent-otel-pi.json");
}

export function isEnabled(env: NodeJS.ProcessEnv = process.env, path = statePath(env)): boolean {
  if (env[FLAG] === "1") return true;
  if (env[FLAG] === "0") return false;
  try {
    return JSON.parse(readFileSync(path, "utf8")).enabled === true;
  } catch {
    return false;
  }
}

export function setEnabled(enabled: boolean, path = statePath()): boolean {
  try {
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, `${JSON.stringify({ enabled })}\n`);
    return true;
  } catch {
    return false;
  }
}
