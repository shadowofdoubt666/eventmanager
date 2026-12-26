import type { EventItem, ReminderOffset } from "./api";

export interface AgendaGroups {
  today: EventItem[];
  tomorrow: EventItem[];
  thisWeek: EventItem[];
  later: EventItem[];
  past: EventItem[];
}

function startOfLocalDay(d: Date): number {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

export function groupEvents(events: EventItem[], nowMs: number): AgendaGroups {
  const nowDate = new Date(nowMs);
  const todayStart = startOfLocalDay(nowDate);
  const tomorrowStart = new Date(nowDate.getFullYear(), nowDate.getMonth(), nowDate.getDate() + 1).getTime();
  const dayAfterTomorrow = new Date(nowDate.getFullYear(), nowDate.getMonth(), nowDate.getDate() + 2).getTime();
  const weekEnd = new Date(nowDate.getFullYear(), nowDate.getMonth(), nowDate.getDate() + 8).getTime();

  const groups: AgendaGroups = {
    today: [],
    tomorrow: [],
    thisWeek: [],
    later: [],
    past: [],
  };

  for (const ev of events) {
    const ms = ev.starts_at * 1000;
    if (ms < nowMs) {
      groups.past.push(ev);
    } else if (ms >= todayStart && ms < tomorrowStart) {
      groups.today.push(ev);
    } else if (ms >= tomorrowStart && ms < dayAfterTomorrow) {
      groups.tomorrow.push(ev);
    } else if (ms >= dayAfterTomorrow && ms < weekEnd) {
      groups.thisWeek.push(ev);
    } else {
      groups.later.push(ev);
    }
  }

  // Show most recent past events first
  groups.past.reverse();
  return groups;
}

const timeFmt = new Intl.DateTimeFormat("en-GB", {
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
});

const weekdayFmt = new Intl.DateTimeFormat("en-US", { weekday: "short" });
const monthDayFmt = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric" });
const monthDayYearFmt = new Intl.DateTimeFormat("en-US", {
  month: "short",
  day: "numeric",
  year: "numeric",
});

export function formatEventTime(
  startsAtSec: number,
  section: "today" | "tomorrow" | "thisWeek" | "later" | "past",
  nowMs: number,
): { primary: string; relative?: string } {
  const d = new Date(startsAtSec * 1000);
  const clock = timeFmt.format(d);
  const sameYear = d.getFullYear() === new Date(nowMs).getFullYear();

  if (section === "today") {
    const diffMin = Math.round((startsAtSec * 1000 - nowMs) / 60000);
    let relative: string | undefined;
    if (diffMin <= 1) {
      relative = "now";
    } else if (diffMin < 60) {
      relative = `in ${diffMin}m`;
    } else if (diffMin < 720) {
      const h = Math.floor(diffMin / 60);
      const m = diffMin % 60;
      relative = m >= 10 ? `in ${h}h ${m}m` : `in ${h}h`;
    }
    return { primary: clock, relative };
  }

  if (section === "tomorrow") {
    return { primary: clock };
  }

  if (section === "thisWeek") {
    return { primary: `${weekdayFmt.format(d)} · ${clock}` };
  }

  const dateLabel = sameYear ? monthDayFmt.format(d) : monthDayYearFmt.format(d);
  return { primary: `${dateLabel} · ${clock}` };
}

export function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

export function toLocalDateInput(date: Date): string {
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}`;
}

export function toLocalTimeInput(date: Date): string {
  return `${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
}

export function combineLocalDateTime(dateStr: string, timeStr: string): number | null {
  const dp = dateStr.split("-").map(Number);
  const tp = timeStr.split(":").map(Number);
  if (dp.length !== 3 || tp.length < 2 || dp.some(Number.isNaN) || tp.some(Number.isNaN)) {
    return null;
  }
  const d = new Date(dp[0], dp[1] - 1, dp[2], tp[0], tp[1], 0, 0);
  if (Number.isNaN(d.getTime())) return null;
  return Math.floor(d.getTime() / 1000);
}

export function formatReminderLabel(offset: ReminderOffset): string {
  switch (offset) {
    case 0:
      return "At time";
    case 15:
      return "15m before";
    case 60:
      return "1h before";
    case 1440:
      return "1d before";
    case 43200:
      return "30d before";
    default:
      return "Off";
  }
}
