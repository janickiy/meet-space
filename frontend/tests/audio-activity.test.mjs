import assert from "node:assert/strict";
import { test } from "node:test";
import { AudioLevelEnvelope } from "../src/audioActivity.ts";

test("conference speech is steady through level changes and short pauses", () => {
  const voice = new AudioLevelEnvelope("speaking");
  assert.equal(voice.update(0.03, 0), 0);
  assert.equal(voice.update(0, 50), 0, "ignore a single click");
  assert.equal(voice.update(0.02, 100), 0);
  assert.equal(voice.update(0.03, 150), 1);
  assert.equal(voice.update(0.4, 200), 1);
  assert.equal(voice.update(0.011, 250), 1);
  assert.equal(voice.update(0, 300), 1);
  assert.equal(voice.update(0, 800), 1, "keep the frame between words");
  assert.equal(voice.update(0.03, 850), 1);
  assert.equal(voice.update(0, 900), 1);
  assert.equal(voice.update(0, 1450), 1);
  assert.equal(voice.update(0, 1500), 0, "clear after sustained silence");
});

test("muting or losing a microphone bypasses the speech hold", () => {
  const voice = new AudioLevelEnvelope("speaking");
  voice.update(0.04, 0);
  assert.equal(voice.update(0.04, 50), 1);
  assert.equal(voice.update(0, 100), 1);
  assert.equal(voice.update(0.04, 150, false), 0);
  assert.equal(voice.update(0.04, 200), 0);
  assert.equal(voice.update(0.04, 250), 1);
  voice.reset();
  assert.equal(voice.level, 0);
});

test("personal calls retain a continuous level and short decay", () => {
  const meter = new AudioLevelEnvelope();
  meter.update(0.03, 0);
  const quiet = meter.update(0.03, 50);
  const loud = meter.update(0.2, 100);
  assert.ok(quiet > 0 && quiet < loud && loud < 1);
  meter.update(0, 150);
  assert.ok(meter.update(0, 200) < loud);
  assert.equal(meter.update(0, 250), 0);
});
