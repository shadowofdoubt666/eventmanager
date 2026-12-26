import { appUrl } from "./basePath";

export type ReminderOffset = null | 0 | 15 | 60 | 1440 | 43200;
export type Recurrence = "none" | "daily" | "weekly" | "monthly" | "yearly";

export interface UserProfile {
  id: string;
  email: string;
  name: string;
  avatar_url: string;
  timezone: string;
  created_at: number;
  last_login_at: number;
}

export interface UserQuotas {
  events_count: number;
  events_limit: number;
  push_count: number;
  push_limit: number;
}

export interface MeResponse {
  user: UserProfile;
  csrf_token: string;
  vapid_public_key: string;
  push_enabled: boolean;
  quotas: UserQuotas;
}

export interface EventItem {
  id: string;
  title: string;
  starts_at: number;
  reminder_offset_min: ReminderOffset;
  reminder_at?: number | null;
  recurrence: Recurrence;
  created_at: number;
  updated_at: number;
}

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

export class OfflineError extends Error {
  constructor() {
    super("Network unavailable");
  }
}

let csrfToken = "";

export function setCsrfToken(token: string) {
  csrfToken = token;
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {};
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
  }
  if (method !== "GET" && method !== "HEAD" && csrfToken) {
    headers["X-CSRF-Token"] = csrfToken;
  }

  let res: Response;
  try {
    res = await fetch(appUrl(path), {
      method,
      credentials: "same-origin",
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
      cache: "no-store",
    });
  } catch {
    throw new OfflineError();
  }

  if (!res.ok) {
    let msg = `Request failed (${res.status})`;
    try {
      const errData = (await res.json()) as { error?: string };
      if (errData?.error) msg = errData.error;
    } catch {
      // keep fallback message
    }
    throw new ApiError(res.status, msg);
  }

  return (await res.json()) as T;
}

export const api = {
  getMe: () => request<MeResponse>("GET", "/api/me"),
  updateTimezone: (timezone: string) =>
    request<{ timezone: string }>("PATCH", "/api/me/timezone", { timezone }),
  logout: () => request<{ ok: boolean }>("POST", "/api/auth/logout"),
  logoutAll: () => request<{ ok: boolean }>("POST", "/api/auth/logout-all"),
  deleteAccount: () => request<{ deleted: boolean }>("DELETE", "/api/me", { confirm: true }),

  listEvents: () => request<{ events: EventItem[] }>("GET", "/api/events"),
  createEvent: (payload: {
    title: string;
    starts_at: number;
    reminder_offset_min: ReminderOffset;
    recurrence: Recurrence;
  }) => request<{ event: EventItem }>("POST", "/api/events", payload),
  updateEvent: (
    id: string,
    payload: {
      title: string;
      starts_at: number;
      reminder_offset_min: ReminderOffset;
      recurrence: Recurrence;
    },
  ) => request<{ event: EventItem }>("PATCH", `/api/events/${encodeURIComponent(id)}`, payload),
  deleteEvent: (id: string) =>
    request<{ deleted: boolean }>("DELETE", `/api/events/${encodeURIComponent(id)}`),
  deletePastEvents: () => request<{ deleted: number }>("DELETE", "/api/events/past"),

  subscribePush: (sub: { endpoint: string; keys: { p256dh: string; auth: string } }) =>
    request<{ subscribed: boolean }>("POST", "/api/push/subscribe", sub),
  unsubscribePush: (endpoint: string) =>
    request<{ subscribed: boolean }>("POST", "/api/push/unsubscribe", { endpoint }),
  testPush: () => request<{ delivered: number }>("POST", "/api/push/test"),
};
