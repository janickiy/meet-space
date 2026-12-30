import test from "node:test";
import assert from "node:assert/strict";
import { deriveFrameKey, FrameSession } from "../src/e2ee/mediaFrame.ts";

/**
 * Преобразует шестнадцатеричную запись контрольного примера в массив байтов.
 *
 * @param text — строка шестнадцатеричных цифр.
 */
const hex = (text) => new Uint8Array(Buffer.from(text, "hex"));

test("RFC 9605 AES-GCM-128 SFrame vector, suite 0x0004", async () => {
  const key = await deriveFrameKey(
    hex("000102030405060708090a0b0c0d0e0f"),
    0x123,
  );
  const aad = hex("4945544620534672616d65205747");
  const pt = hex("64726166742d696574662d736672616d652d656e63");
  const ct = hex(
    "9901234567b7412c2513a1b66dbb48841bbaf17f598751176ad847681a69c6d0b091c07018ce4adb34eb",
  );
  assert.deepEqual(await key.seal(0x4567, aad, pt), ct);
  assert.deepEqual(await key.open(0x4567, aad, ct, 5), pt);
  await assert.rejects(key.seal(2 ** 32, aad, pt));
});

test("MLS leaf and source isolation, replay, metadata integrity and rekey", async () => {
  const base = crypto.getRandomValues(new Uint8Array(16));
  const a = new FrameSession(base.slice(), 3, 2),
    b = new FrameSession(base.slice(), 3, 0);
  const next = new FrameSession(
    crypto.getRandomValues(new Uint8Array(16)),
    3,
    0,
  );
  const plain = crypto.getRandomValues(new Uint8Array(32));
  for (const source of [0, 1, 2, 3]) {
    const video = !!(source % 2),
      prefix = video ? 10 : 1;
    for (let i = 0; i < 257; ++i) {
      const cipher = await a.send(source, plain, prefix);
      assert.deepEqual(cipher.slice(0, prefix), plain.slice(0, prefix));
      if (i === 0) {
        for (const pos of [0, prefix, prefix + 1, cipher.length - 1]) {
          const bad = cipher.slice();
          bad[pos] ^= 1;
          await assert.rejects(b.receive(video, bad, prefix));
        }
        await assert.rejects(b.receive(video, plain, prefix));
        await assert.rejects(a.receive(video, cipher, prefix));
        await assert.rejects(next.receive(video, cipher, prefix));
        await assert.rejects(b.receive(!video, cipher, prefix));
      }
      assert.deepEqual(await b.receive(video, cipher, prefix), plain);
      await assert.rejects(b.receive(video, cipher, prefix));
    }
  }
});
