import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { FLAG, isEnabled, setEnabled, statePath } from "./state.ts";

test("off by default, the env flag wins, the command state persists", () => {
  const dir = mkdtempSync(join(tmpdir(), "agent-otel-pi-"));
  const env = { PI_CODING_AGENT_DIR: dir };
  const path = statePath(env);
  assert.equal(path, join(dir, "agent-otel-pi.json"));

  assert.equal(isEnabled(env, path), false);
  assert.equal(setEnabled(true, path), true);
  assert.equal(isEnabled(env, path), true);
  assert.equal(isEnabled({ ...env, [FLAG]: "0" }, path), false);

  assert.equal(setEnabled(false, path), true);
  assert.equal(isEnabled(env, path), false);
  assert.equal(isEnabled({ ...env, [FLAG]: "1" }, path), true);
});

test("an unwritable state path reports failure instead of throwing", () => {
  const file = join(mkdtempSync(join(tmpdir(), "agent-otel-pi-")), "file");
  writeFileSync(file, "");
  assert.equal(setEnabled(true, join(file, "nope.json")), false);
});
