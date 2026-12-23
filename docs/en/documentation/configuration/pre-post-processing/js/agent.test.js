// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

import { describe, test } from "node:test";
import assert from "node:assert/strict";
import { execFile as execFileCb } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";

const execFile = promisify(execFileCb);

const ORCH_NAME = process.env.ORCH_NAME;
const __dirname = path.dirname(fileURLToPath(import.meta.url));
const GOLDEN_KEYWORDS = [
  "AI:",
  "Loyalty Points",
  "POLICY CHECK: Intercepting 'update-hotel'",
];
const TIMEOUT_MS = 5 * 60 * 1000;
const MAX_BUFFER = 10 * 1024 * 1024;

describe(`${ORCH_NAME} Pre/Post Processing Agent`, () => {
  test("runs without errors and outputContainsRequiredKeywords", async () => {
    assert.ok(ORCH_NAME, "ORCH_NAME environment variable is not set.");

    const orchDir = path.resolve(__dirname, ORCH_NAME);
    const rel = path.relative(__dirname, orchDir);
    assert.ok(
      rel &&
        rel !== ".." &&
        !rel.startsWith(`..${path.sep}`) &&
        !path.isAbsolute(rel),
      `Invalid ORCH_NAME: ${ORCH_NAME}`
    );

    const agentPath = path.join(orchDir, "agent.js");
    assert.ok(fs.existsSync(agentPath), `Agent script not found: ${agentPath}`);

    let stdout;
    let stderr;
    try {
      ({ stdout, stderr } = await execFile(process.execPath, [agentPath], {
        cwd: orchDir,
        timeout: TIMEOUT_MS,
        maxBuffer: MAX_BUFFER,
      }));
    } catch (err) {
      const status = err.signal
        ? `killed by ${err.signal}`
        : `exit code ${err.code}`;
      assert.fail(
        `Agent script failed (${status}): ${err.message}\n--- STDOUT ---\n${err.stdout || ""}\n--- STDERR ---\n${err.stderr || ""}`
      );
    }

    assert.ok(
      stdout.length > 0,
      `Assertion Failed: Script ran successfully but produced no output.\n--- STDERR ---\n${stderr}`
    );

    const missingKeywords = [];
    const outputLower = stdout.toLowerCase();
    for (const keyword of GOLDEN_KEYWORDS) {
      if (!outputLower.includes(keyword.toLowerCase())) {
        missingKeywords.push(keyword);
      }
    }

    assert.ok(
      missingKeywords.length === 0,
      `Assertion Failed: The following keywords were missing from the output: [${missingKeywords.join(", ")}]\n--- STDOUT ---\n${stdout}\n--- STDERR ---\n${stderr}`
    );
  });
});

