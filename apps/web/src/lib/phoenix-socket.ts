import { apiClient } from "./api-client";

export type PhoenixFrame = [
  joinRef: string | null,
  ref: string | null,
  topic: string,
  event: string,
  payload: Record<string, unknown>,
];

export type EventCallback = (payload: Record<string, unknown>) => void;

interface PendingPush {
  resolve: (payload: Record<string, unknown>) => void;
  reject: (err: Error) => void;
  timer: ReturnType<typeof setTimeout>;
}

export function encodePhoenixFrame(frame: PhoenixFrame): string {
  return JSON.stringify(frame);
}

export function decodePhoenixFrame(raw: string): PhoenixFrame | null {
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed) || parsed.length < 5) {
      return null;
    }
    return [
      parsed[0] === null ? null : String(parsed[0]),
      parsed[1] === null ? null : String(parsed[1]),
      String(parsed[2]),
      String(parsed[3]),
      (typeof parsed[4] === "object" && parsed[4] !== null ? parsed[4] : {}) as Record<
        string,
        unknown
      >,
    ];
  } catch {
    return null;
  }
}

export class PhoenixSocketClient {
  private ws: WebSocket | null = null;
  private refCounter = 0;
  private connectPromise: Promise<void> | null = null;
  private heartbeatTimer: ReturnType<typeof setInterval> | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private closedExplicitly = false;
  private reconnectAttempt = 0;
  private readonly pending = new Map<string, PendingPush>();
  private readonly joinedTopics = new Map<string, string>();
  private readonly listeners = new Map<string, Map<string, Set<EventCallback>>>();

  private nextRef(): string {
    this.refCounter += 1;
    return String(this.refCounter);
  }

  private getWsBaseUrl(): string {
    return (
      process.env.NEXT_PUBLIC_REALTIME_WS_URL ??
      "ws://127.0.0.1:4000/socket/websocket"
    );
  }

  async connect(): Promise<void> {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      return;
    }
    if (this.connectPromise) {
      return this.connectPromise;
    }

    this.closedExplicitly = false;
    this.connectPromise = (async () => {
      const { ticket } = await apiClient.issueWsTicket();
      const separator = this.getWsBaseUrl().includes("?") ? "&" : "?";
      const url = `${this.getWsBaseUrl()}${separator}vsn=2.0.0`;

      await new Promise<void>((resolve, reject) => {
        const socket = new WebSocket(url, ["bidpulse.v1", `bidpulse-ticket.${ticket}`]);
        this.ws = socket;

        socket.onopen = () => {
          this.reconnectAttempt = 0;
          this.startHeartbeat();
          void this.rejoinTopics();
          resolve();
        };

        socket.onerror = () => {
          reject(new Error("WebSocket connection failed"));
        };

        socket.onmessage = (msgEvent) => {
          if (typeof msgEvent.data !== "string") {
            return;
          }
          const frame = decodePhoenixFrame(msgEvent.data);
          if (frame) {
            this.handleFrame(frame);
          }
        };

        socket.onclose = () => {
          this.stopHeartbeat();
          this.rejectAllPending("WebSocket disconnected");
          this.ws = null;
          if (!this.closedExplicitly) {
            this.scheduleReconnect();
          }
        };
      });
    })();

    try {
      await this.connectPromise;
    } finally {
      this.connectPromise = null;
    }
  }

  disconnect(): void {
    this.closedExplicitly = true;
    this.stopHeartbeat();
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    this.joinedTopics.clear();
    this.rejectAllPending("Socket closed");
    if (this.ws) {
      this.ws.close(1000, "client_logout");
      this.ws = null;
    }
  }

  async join(topic: string, payload: Record<string, unknown> = {}): Promise<Record<string, unknown>> {
    await this.connect();
    const joinRef = this.nextRef();
    this.joinedTopics.set(topic, joinRef);
    const resp = await this.sendWithReply(joinRef, joinRef, topic, "phx_join", payload);
    const status = resp.status;
    if (status === "error") {
      this.joinedTopics.delete(topic);
      throw new Error(JSON.stringify(resp.response ?? "join_failed"));
    }
    return (resp.response ?? {}) as Record<string, unknown>;
  }

  leave(topic: string): void {
    const joinRef = this.joinedTopics.get(topic) ?? null;
    this.joinedTopics.delete(topic);
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(encodePhoenixFrame([joinRef, this.nextRef(), topic, "phx_leave", {}]));
    }
  }

  async push(
    topic: string,
    event: string,
    payload: Record<string, unknown>
  ): Promise<Record<string, unknown>> {
    await this.connect();
    const joinRef = this.joinedTopics.get(topic) ?? null;
    const ref = this.nextRef();
    const reply = await this.sendWithReply(joinRef, ref, topic, event, payload);
    if (reply.status === "error") {
      const errObj = (reply.response ?? {}) as Record<string, unknown>;
      const msg =
        typeof errObj.message === "string"
          ? errObj.message
          : typeof errObj.reason === "string"
            ? errObj.reason
            : "command rejected";
      throw new Error(msg);
    }
    return (reply.response ?? {}) as Record<string, unknown>;
  }

  on(topic: string, event: string, cb: EventCallback): () => void {
    let topicMap = this.listeners.get(topic);
    if (!topicMap) {
      topicMap = new Map();
      this.listeners.set(topic, topicMap);
    }
    let set = topicMap.get(event);
    if (!set) {
      set = new Set();
      topicMap.set(event, set);
    }
    set.add(cb);

    return () => {
      set?.delete(cb);
    };
  }

  private sendWithReply(
    joinRef: string | null,
    ref: string,
    topic: string,
    event: string,
    payload: Record<string, unknown>
  ): Promise<Record<string, unknown>> {
    return new Promise((resolve, reject) => {
      if (!this.ws || this.ws.readyState !== WebSocket.OPEN) {
        reject(new Error("WebSocket not connected"));
        return;
      }
      const timer = setTimeout(() => {
        this.pending.delete(ref);
        reject(new Error(`Timeout waiting for ${topic}:${event}`));
      }, 6000);

      this.pending.set(ref, { resolve, reject, timer });
      this.ws.send(encodePhoenixFrame([joinRef, ref, topic, event, payload]));
    });
  }

  private handleFrame([, ref, topic, event, payload]: PhoenixFrame): void {
    if (event === "phx_reply" && ref) {
      const pending = this.pending.get(ref);
      if (pending) {
        clearTimeout(pending.timer);
        this.pending.delete(ref);
        pending.resolve(payload);
      }
      return;
    }

    const topicMap = this.listeners.get(topic);
    const callbacks = topicMap?.get(event);
    if (callbacks) {
      for (const cb of callbacks) {
        cb(payload);
      }
    }
  }

  private async rejoinTopics(): Promise<void> {
    for (const [topic] of this.joinedTopics.entries()) {
      const joinRef = this.nextRef();
      this.joinedTopics.set(topic, joinRef);
      try {
        await this.sendWithReply(joinRef, joinRef, topic, "phx_join", {});
      } catch {
        // Retry handled on next reconnect cycle if connection drops.
      }
    }
  }

  private startHeartbeat(): void {
    this.stopHeartbeat();
    this.heartbeatTimer = setInterval(() => {
      if (this.ws && this.ws.readyState === WebSocket.OPEN) {
        this.ws.send(encodePhoenixFrame([null, this.nextRef(), "phoenix", "heartbeat", {}]));
      }
    }, 25_000);
  }

  private stopHeartbeat(): void {
    if (this.heartbeatTimer) {
      clearInterval(this.heartbeatTimer);
      this.heartbeatTimer = null;
    }
  }

  private scheduleReconnect(): void {
    if (this.reconnectTimer || this.joinedTopics.size === 0) {
      return;
    }
    this.reconnectAttempt += 1;
    const delayMs = Math.min(15_000, 500 * Math.pow(2, this.reconnectAttempt - 1));
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      if (!this.closedExplicitly) {
        void this.connect().catch(() => {
          this.scheduleReconnect();
        });
      }
    }, delayMs);
  }

  private rejectAllPending(reason: string): void {
    for (const [ref, item] of this.pending.entries()) {
      clearTimeout(item.timer);
      item.reject(new Error(reason));
      this.pending.delete(ref);
    }
  }
}

export const sharedSocket = new PhoenixSocketClient();
