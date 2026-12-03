import { describe, expect, it } from "vitest";

import { readBoundedJSON } from "../../src/http";

describe("bounded JSON requests", () => {
  it("keeps the request-too-large result when stream cancellation also fails", async () => {
    let cancelled = false;
    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(new Uint8Array([1, 2]));
      },
      cancel() {
        cancelled = true;
        throw new Error("transport cancellation failed");
      },
    });
    const request = new Request("https://dashboard.example/api/device/enroll", {
      method: "POST",
      body: stream,
      duplex: "half",
    } as RequestInit & { duplex: "half" });

    await expect(readBoundedJSON(request, 1)).rejects.toThrow("request too large");
    expect(cancelled).toBe(true);
  });
});
