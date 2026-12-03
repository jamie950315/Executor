import { applyD1Migrations, env, runInDurableObject, SELF } from "cloudflare:test";
import { importJWK, SignJWT } from "jose";
import { beforeAll, beforeEach, describe, expect, inject, it } from "vitest";
import vectors from "../../../internal/relay/testdata/wire-vectors.json";

import {
  canonicalDeviceChallenge,
  canonicalDeviceRefresh,
  encodeBase64URL,
  type DeviceRefresh,
  type GrantClaims,
} from "../../src/shared/crypto";
import { decodeEnvelope, makeEnvelope, type RecoveryEnvelope } from "../../src/shared/wire";

const dashboardOrigin = "https://dashboard.example";
const accessIssuer = "https://executor-test.cloudflareaccess.com";
const accessAudience = "test-access-audience";
const accessSubject = "access-user-1";
const deviceID = "device-vector-1";
const enrollmentToken = "test-enrollment-token";
const recoveryMarker = "SENSITIVE_RECOVERY_CIPHERTEXT_MARKER";

let accessPrivateKey: Awaited<ReturnType<typeof importJWK>>;
let devicePrivateKey: CryptoKey;

beforeAll(async () => {
  accessPrivateKey = await importJWK(inject("accessPrivateJWK"), "RS256");
  devicePrivateKey = await crypto.subtle.importKey(
    "jwk",
    {
      kty: "EC",
      crv: "P-256",
      x: vectors.test_only_device_private_key.x,
      y: vectors.test_only_device_private_key.y,
      d: vectors.test_only_device_private_key.d,
    },
    { name: "ECDSA", namedCurve: "P-256" },
    false,
    ["sign"],
  );
});

beforeEach(async () => {
  await applyD1Migrations(env.DB, inject("migrations"));
  await env.DB.batch([
    env.DB.prepare("DELETE FROM audits"),
    env.DB.prepare("DELETE FROM devices"),
    env.DB.prepare("DELETE FROM device_tombstones"),
  ]);
});

describe("Access-authenticated device control", () => {
  it("rejects unauthenticated and invalid Access requests and removes the unlock route", async () => {
    const socket = await enrolledAuthenticatedSocket();

    const missingAccess = await SELF.fetch(`${dashboardOrigin}/api/devices/${deviceID}/call`, {
      method: "POST",
      headers: { "content-type": "application/json", origin: dashboardOrigin },
      body: JSON.stringify({ method: "device_status", arguments: {} }),
    });
    expect(missingAccess.status).toBe(401);

    const invalidAccess = await SELF.fetch(`${dashboardOrigin}/api/devices/${deviceID}/call`, {
      method: "POST",
      headers: {
        "cf-access-jwt-assertion": "not-a-valid-jwt",
        "content-type": "application/json",
        origin: dashboardOrigin,
      },
      body: JSON.stringify({ method: "device_status", arguments: {} }),
    });
    expect(invalidAccess.status).toBe(401);

    const accessToken = await makeAccessToken();
    const removedUnlock = await SELF.fetch(`${dashboardOrigin}/api/devices/${deviceID}/unlock`, {
      method: "POST",
      headers: controlHeaders(accessToken),
      body: JSON.stringify({ envelope: {} }),
    });
    expect(removedUnlock.status).toBe(404);
    await expect(noMessage(socket, 20)).resolves.toBe(true);
    socket.close(1000, "test complete");
  });

  it("relays Access-authenticated owner calls without unlock cookies and correlates each response", async () => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);
    const argumentMarker = "SENSITIVE_CALL_ARGUMENT_MARKER";

    const callPromise = controlRequest("call", unlocked, {
      method: "device_status",
      arguments: { marker: argumentMarker },
    });
    const request = decodeEnvelope(await nextMessage(socket));
    expect(request.type).toBe("request");
    if (request.type !== "request") {
      throw new Error("expected request");
    }
    expect(request.payload).toEqual({
      request_id: request.payload.request_id,
      method: "device_status",
      arguments: {
        authorization: {
          access_subject: accessSubject,
        },
        input: { marker: argumentMarker },
      },
    });
    const responseEnvelope = makeEnvelope("response", "device-call-response", {
      request_id: request.payload.request_id,
      result: { ready: true },
    });
    socket.send(JSON.stringify(responseEnvelope));

    const response = await callPromise;
    expect(response.status).toBe(200);
    expect(response.headers.get("set-cookie")).toBeNull();
    expect(response.headers.get("content-type")).toBe("application/x-ndjson; charset=utf-8");
    expect(new TextDecoder().decode(await response.arrayBuffer()).trim()).toBe(
      JSON.stringify(responseEnvelope),
    );
    const audits = await env.DB.prepare("SELECT * FROM audits ORDER BY id").all();
    expect(JSON.stringify(audits.results)).not.toContain(argumentMarker);
    expect(audits.results).toContainEqual(
      expect.objectContaining({ action: "device_status", outcome: "forwarded" }),
    );
    socket.close(1000, "test complete");
  });

  it("waits for actual relay bytes before committing an HTTP 200", async () => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);
    const callPromise = controlRequest("call", unlocked, { method: "filesystem_read", arguments: {} });
    const request = decodeEnvelope(await nextMessage(socket));
    if (request.type !== "request") throw new Error("expected request");
    const early = await Promise.race([
      callPromise.then((response) => ({ state: "headers" as const, status: response.status })),
      scheduler.wait(50).then(() => ({ state: "pending" as const })),
    ]);
    socket.send(JSON.stringify(makeEnvelope("response", "first-byte-result", {
      request_id: request.payload.request_id, result: { content: "", eof: true },
    })));
    const response = await callPromise;
    await response.arrayBuffer();
    socket.close(1000, "test complete");
    expect(early).toEqual({ state: "pending" });
    expect(response.status).toBe(200);
    expect(response.headers.get("x-executor-request-id")).toBe(request.payload.request_id);
  });

  it.each(["close", "error"] as const)("returns a nonempty HTTP error when relay %s occurs before the first byte", async (event) => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);
    const callPromise = controlRequest("call", unlocked, { method: "filesystem_read", arguments: {} });
    const request = decodeEnvelope(await nextMessage(socket));
    if (request.type !== "request") throw new Error("expected request");
    await scheduler.wait(30);
    await runInDurableObject(env.DEVICE_RELAY.getByName(deviceID), async (instance, state) => {
      const server = state.getWebSockets("device")[0];
      if (server === undefined) throw new Error("missing socket");
      if (event === "close") await instance.webSocketClose(server);
      else await instance.webSocketError(server);
    });
    const response = await callPromise;
    let body = "";
    let readFailed = false;
    try { body = await response.text(); } catch { readFailed = true; }
    socket.close(1000, "test complete");
    console.log(JSON.stringify({ fixture: `before-first-byte-${event}`, status: response.status, bytes: new TextEncoder().encode(body).byteLength, readFailed }));
    expect(response.status).toBe(502);
    expect(readFailed).toBe(false);
    expect(JSON.parse(body)).toMatchObject({ code: "relay_stream_failed", request_id: request.payload.request_id, outcome: "unconfirmed" });
    expect(response.headers.get("x-executor-request-id")).toBe(request.payload.request_id);
  });

  it("returns a nonempty HTTP error when the device connection is replaced before first byte", async () => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);
    const pending = controlRequest("call", unlocked, { method: "filesystem_read", arguments: {} });
    const request = decodeEnvelope(await nextMessage(socket));
    if (request.type !== "request") throw new Error("expected request");
    const replacement = await connectReadySocket();
    const response = await pending;
    expect(response.status).toBe(502);
    expect(await response.json()).toMatchObject({ code: "relay_stream_failed", request_id: request.payload.request_id, outcome: "unconfirmed" });
    await expect(noMessage(replacement, 20)).resolves.toBe(true);
    // A later explicit call succeeds; the abandoned call is never replayed.
    const nextCall = controlRequest("call", unlocked, { method: "device_status", arguments: {} });
    const next = decodeEnvelope(await nextMessage(replacement));
    if (next.type !== "request") throw new Error("expected request");
    replacement.send(JSON.stringify(makeEnvelope("response", "reconnected", { request_id: next.payload.request_id, result: { ready: true } })));
    const recovered = await nextCall;
    expect(recovered.status).toBe(200);
    await recovered.arrayBuffer();
    replacement.close(1000, "test complete");
  });

  it("returns a nonempty HTTP error at the existing relay deadline", async () => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);
    const pending = controlRequest("call", unlocked, { method: "filesystem_read", arguments: {} });
    const request = decodeEnvelope(await nextMessage(socket));
    if (request.type !== "request") throw new Error("expected request");
    const cancellation = decodeEnvelope(await nextMessage(socket));
    expect(cancellation).toMatchObject({ type: "cancellation", payload: { request_id: request.payload.request_id } });
    const response = await pending;
    expect(response.status).toBe(502);
    expect(await response.json()).toMatchObject({ code: "relay_stream_failed", request_id: request.payload.request_id, outcome: "unconfirmed" });
    socket.close(1000, "test complete");
  }, 15_000);

  it("preserves a delivered chunk and rejects subsequent transport loss", async () => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);
    const pending = controlRequest("call", unlocked, { method: "filesystem_read", arguments: {} });
    const request = decodeEnvelope(await nextMessage(socket));
    if (request.type !== "request") throw new Error("expected request");
    const chunk = makeEnvelope("stream_chunk", "before-loss", { request_id: request.payload.request_id, sequence: 0, data: btoa("{}"), final: false });
    socket.send(JSON.stringify(chunk));
    const response = await pending;
    expect(response.status).toBe(200);
    const reader = response.body!.getReader();
    const first = await reader.read();
    expect(first.done).toBe(false);
    expect(new TextDecoder().decode(first.value)).toBe(`${JSON.stringify(chunk)}\n`);
    const rejected = expect(reader.read()).rejects.toThrow();
    socket.close(1000, "controlled transport loss");
    await rejected;
    reader.releaseLock();
  });

  it("preserves a completed device response when the forwarded audit insert fails", async () => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);
    await env.DB.prepare(`CREATE TRIGGER fail_forwarded_audit BEFORE INSERT ON audits
      WHEN NEW.outcome = 'forwarded' BEGIN SELECT RAISE(ABORT, 'test audit unavailable'); END`).run();
    try {
      const pending = controlRequest("call", unlocked, { method: "filesystem_write", arguments: {} });
      const request = decodeEnvelope(await nextMessage(socket));
      if (request.type !== "request") throw new Error("expected request");
      const expected = makeEnvelope("response", "completed-write", { request_id: request.payload.request_id, result: { writtenBytes: 17 } });
      socket.send(JSON.stringify(expected));
      const response = await pending;
      expect(response.status).toBe(200);
      expect(new TextDecoder().decode(await response.arrayBuffer()).trim()).toBe(JSON.stringify(expected));
      await expect(noMessage(socket, 20)).resolves.toBe(true);
    } finally {
      await env.DB.prepare("DROP TRIGGER fail_forwarded_audit").run();
      socket.close(1000, "test complete");
    }
  });

  it("rejects unknown methods without relaying or persisting the untrusted method", async () => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);
    const sensitiveMethod = "SENSITIVE_METHOD_MARKER";
    const callPromise = controlRequest("call", unlocked, {
      method: sensitiveMethod,
      arguments: {},
    });
    const outcome = await Promise.race([
      nextMessage(socket).then((message) => ({ kind: "message" as const, message })),
      callPromise.then((response) => ({ kind: "response" as const, response })),
    ]);
    if (outcome.kind === "message") {
      const request = decodeEnvelope(outcome.message);
      if (request.type === "request") {
        socket.send(
          JSON.stringify(
            makeEnvelope("response", "unsupported-response", {
              request_id: request.payload.request_id,
              failure: { code: "unsupported_method" },
            }),
          ),
        );
      }
    }
    const response = outcome.kind === "response" ? outcome.response : await callPromise;
    expect(outcome.kind).toBe("response");
    expect(response.status).toBe(400);
    await expect(response.json()).resolves.toEqual({ error: "invalid request" });
    const audits = await env.DB.prepare("SELECT action FROM audits ORDER BY id").all();
    expect(JSON.stringify(audits.results)).not.toContain(sensitiveMethod);
    socket.close(1000, "test complete");
  });

  it("streams bounded, ordered response chunks without buffering a combined result", async () => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);
    const callPromise = controlRequest("call", unlocked, {
      method: "terminal_output",
      arguments: {},
    });
    const request = decodeEnvelope(await nextMessage(socket));
    if (request.type !== "request") {
      throw new Error("expected request");
    }
    const chunks = [
      makeEnvelope("stream_chunk", "stream-0", {
        request_id: request.payload.request_id,
        sequence: 0,
        data: btoa("first"),
        final: false,
      }),
      makeEnvelope("stream_chunk", "stream-1", {
        request_id: request.payload.request_id,
        sequence: 1,
        data: btoa("second"),
        final: true,
      }),
    ];
    socket.send(JSON.stringify(chunks[0]));
    socket.send(JSON.stringify(chunks[1]));

    const response = await callPromise;
    const lines = new TextDecoder()
      .decode(await response.arrayBuffer())
      .trim()
      .split("\n");
    expect(lines).toEqual(chunks.map((chunk) => JSON.stringify(chunk)));
    socket.close(1000, "test complete");
  });

  it.each(["status", "ice", "start", "renew", "stop"])("requires valid Cloudflare Access for live desktop %s", async (action) => {
    const socket = await enrolledAuthenticatedSocket();
    const body = { method: "desktop_live", arguments: { action } };
    const missingAccess = await SELF.fetch(`${dashboardOrigin}/api/devices/${deviceID}/call`, {
      method: "POST",
      headers: { "content-type": "application/json", origin: dashboardOrigin },
      body: JSON.stringify(body),
    });
    expect(missingAccess.status).toBe(401);
    const invalidAccess = await SELF.fetch(`${dashboardOrigin}/api/devices/${deviceID}/call`, {
      method: "POST",
      headers: controlHeaders("invalid.jwt.token"),
      body: JSON.stringify(body),
    });
    expect(invalidAccess.status).toBe(401);
    await expect(noMessage(socket, 20)).resolves.toBe(true);
    socket.close(1000, "test complete");
  });

  it("returns 503 without queueing when the device is offline", async () => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);
    socket.close(1000, "go offline");
    await eventually(async () => (await deviceState()) === "offline");

    const response = await controlRequest("call", unlocked, {
      method: "device_status",
      arguments: {},
    });
    expect(response.status).toBe(503);
    await expect(response.json()).resolves.toEqual({ error: "device offline" });
  });

  it("rejects DELETE without the canonical trailing slash", async () => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);

    const response = await controlRequest("delete-no-slash", unlocked, {}, "DELETE");
    expect(response.status).toBe(404);
    await expect(response.json()).resolves.toEqual({ error: "not found" });
    await expect(
      env.DB.prepare("SELECT device_id FROM devices WHERE device_id = ?").bind(deviceID).first(),
    ).resolves.toEqual(expect.objectContaining({ device_id: deviceID }));
    socket.close(1000, "test complete");
  });

  it("accepts canonical trailing-slash DELETE under Access auth and leaves no registry row", async () => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);

    const closed = nextClose(socket);
    const response = await controlRequest("delete", unlocked, {}, "DELETE");
    expect(response.status).toBe(200);
    await expect(response.json()).resolves.toEqual({ deleted: true });
    await expect(
      env.DB.prepare("SELECT device_id FROM devices WHERE device_id = ?").bind(deviceID).first(),
    ).resolves.toBeNull();
    const audits = await env.DB.prepare("SELECT * FROM audits ORDER BY id").all();
    expect(audits.results).toContainEqual(
      expect.objectContaining({ action: "device.delete", outcome: "success" }),
    );
    await closed;
  });

  it("keeps a monotonic deletion tombstone so an old generation cannot resurrect", async () => {
    const socket = await enrolledAuthenticatedSocket();
    const unlocked = await unlock(socket);
    const closed = nextClose(socket);
    const deleted = await controlRequest("delete", unlocked, {}, "DELETE");
    expect(deleted.status).toBe(200);
    await closed;

    expect((await enrollDeviceGeneration(7)).status).toBe(409);
    expect((await enrollDeviceGeneration(8)).status).toBe(409);
    expect((await enrollDeviceGeneration(9)).status).toBe(201);
  });
});

interface UnlockedSession {
  accessToken: string;
}

async function unlock(_socket: WebSocket): Promise<UnlockedSession> {
  return { accessToken: await makeAccessToken() };
}

async function controlRequest(
  suffix: string,
  session: UnlockedSession,
  body: unknown,
  method = "POST",
): Promise<Response> {
  const path =
    suffix === "delete"
      ? `/api/devices/${deviceID}/`
      : suffix === "delete-no-slash"
        ? `/api/devices/${deviceID}`
        : `/api/devices/${deviceID}/${suffix}`;
  return SELF.fetch(`${dashboardOrigin}${path}`, {
    method,
    headers: controlHeaders(session.accessToken),
    body: JSON.stringify(body),
  });
}

function controlHeaders(accessToken: string): HeadersInit {
  return {
    "cf-access-jwt-assertion": accessToken,
    "content-type": "application/json",
    origin: dashboardOrigin,
  };
}

async function enrolledAuthenticatedSocket(): Promise<WebSocket> {
  const enrolled = await enrollDeviceGeneration(7);
  expect(enrolled.status).toBe(201);
  return connectReadySocket();
}

async function connectReadySocket(): Promise<WebSocket> {
  const response = await SELF.fetch(`${dashboardOrigin}/api/device/connect/${deviceID}`, {
    headers: { upgrade: "websocket" },
  });
  expect(response.status).toBe(101);
  const socket = response.webSocket as WebSocket;
  socket.accept();
  const offer = decodeEnvelope(await nextMessage(socket));
  expect(offer.type).toBe("version_negotiation");
  if (offer.type !== "version_negotiation") {
    throw new Error("expected version negotiation");
  }
  socket.send(
    JSON.stringify(
      makeEnvelope("version_negotiation", offer.message_id, { supported_versions: [1] }),
    ),
  );
  const challenge = JSON.parse(await nextMessage(socket)) as { nonce: string; issued_at: number };
  const signature = new Uint8Array(
    await crypto.subtle.sign(
      { name: "ECDSA", hash: "SHA-256" },
      devicePrivateKey,
      new TextEncoder().encode(canonicalDeviceChallenge(deviceID, challenge.nonce, challenge.issued_at)),
    ),
  );
  socket.send(
    JSON.stringify({
      version: 1,
      type: "device_challenge_response",
      nonce: challenge.nonce,
      issued_at: challenge.issued_at,
      signature: encodeBase64URL(signature),
    }),
  );
  expect(JSON.parse(await nextMessage(socket))).toEqual({ version: 1, type: "device_authenticated" });
  const refresh: DeviceRefresh = {
    device_id: deviceID,
    generation: 7,
    name: "Vector Device",
    platform: "darwin",
    arch: "arm64",
    executor_version: "dev",
    mcp_url: "https://device.example/mcp",
    issued_at: Math.floor(Date.now() / 1000) - 5,
  };
  const refreshSignature = new Uint8Array(
    await crypto.subtle.sign(
      { name: "ECDSA", hash: "SHA-256" },
      devicePrivateKey,
      new TextEncoder().encode(canonicalDeviceRefresh(refresh)),
    ),
  );
  socket.send(
    JSON.stringify({
      version: 1,
      type: "device_refresh",
      ...refresh,
      signature: encodeBase64URL(refreshSignature),
    }),
  );
  expect(JSON.parse(await nextMessage(socket))).toEqual({
    version: 1,
    type: "device_refreshed",
    generation: 7,
  });
  return socket;
}

function enrollDeviceGeneration(generation: number): Promise<Response> {
  return SELF.fetch(`${dashboardOrigin}/api/device/enroll`, {
    method: "POST",
    headers: {
      authorization: `Bearer ${enrollmentToken}`,
      "content-type": "application/json",
      origin: dashboardOrigin,
    },
    body: JSON.stringify({
      device_id: deviceID,
      name: "Vector Device",
      platform: "darwin",
      arch: "arm64",
      version: "0.1.0",
      mcp_url: "https://device.example/mcp",
      public_jwk: vectors.device_public_key,
      generation,
    }),
  });
}

async function signGrant(browserID: string): Promise<string> {
  const now = Math.floor(Date.now() / 1000);
  const claims: GrantClaims = {
    version: 1,
    device_id: deviceID,
    access_subject: accessSubject,
    browser_id: browserID,
    generation: 7,
    issued_at: now,
    expires_at: now + 3600,
    jti: crypto.randomUUID(),
  };
  const header = encodeBase64URL(
    new TextEncoder().encode(
      JSON.stringify({ alg: "ES256", typ: "executor-device-grant+jwt", version: 1 }),
    ),
  );
  const payload = encodeBase64URL(new TextEncoder().encode(JSON.stringify(claims)));
  const signature = new Uint8Array(
    await crypto.subtle.sign(
      { name: "ECDSA", hash: "SHA-256" },
      devicePrivateKey,
      new TextEncoder().encode(`${header}.${payload}`),
    ),
  );
  return `${header}.${payload}.${encodeBase64URL(signature)}`;
}

async function makeAccessToken(): Promise<string> {
  const now = Math.floor(Date.now() / 1000);
  return new SignJWT({})
    .setProtectedHeader({ alg: "RS256", kid: "access-test-key" })
    .setIssuer(accessIssuer)
    .setAudience(accessAudience)
    .setSubject(accessSubject)
    .setIssuedAt(now)
    .setNotBefore(now - 1)
    .setExpirationTime(now + 300)
    .sign(accessPrivateKey);
}

function requiredHeader(response: Response, name: string): string {
  const value = response.headers.get(name);
  if (value === null) {
    throw new Error(`missing ${name}`);
  }
  return value;
}

function cookiePair(setCookie: string): string {
  return setCookie.split(";", 1)[0] ?? "";
}

function nextMessage(socket: WebSocket): Promise<string> {
  return new Promise((resolve, reject) => {
    socket.addEventListener(
      "message",
      (event) => (typeof event.data === "string" ? resolve(event.data) : reject(new Error("binary message"))),
      { once: true },
    );
  });
}

function nextClose(socket: WebSocket): Promise<CloseEvent> {
  return new Promise((resolve) => socket.addEventListener("close", resolve, { once: true }));
}

async function noMessage(socket: WebSocket, milliseconds: number): Promise<boolean> {
  return Promise.race([
    nextMessage(socket).then(() => false),
    scheduler.wait(milliseconds).then(() => true),
  ]);
}

async function eventually(check: () => Promise<boolean>): Promise<void> {
  for (let attempt = 0; attempt < 50; attempt += 1) {
    if (await check()) {
      return;
    }
    await scheduler.wait(2);
  }
  throw new Error("condition not met");
}

async function deviceState(): Promise<string | null> {
  const row = await env.DB.prepare("SELECT state FROM devices WHERE device_id = ?")
    .bind(deviceID)
    .first<{ state: string }>();
  return row?.state ?? null;
}
