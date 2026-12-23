import { Bell, Repeat } from "lucide-react";
import type { EventItem } from "../lib/api";
import { formatEventTime } from "../lib/agenda";

interface EventRowProps {
  event: EventItem;
  section: "today" | "tomorrow" | "thisWeek" | "later" | "past";
  nowMs: number;
  disabled: boolean;
  onSelect: (ev: EventItem) => void;
}

export function EventRow({ event, section, nowMs, disabled, onSelect }: EventRowProps) {
  const { primary, relative } = formatEventTime(event.starts_at, section, nowMs);
  const isPast = section === "past";

  return (
    <button
      type="button"
      disabled={disabled}
      onClick={() => onSelect(event)}
      className="event-row flex min-h-[60px] w-full cursor-pointer items-center justify-between gap-4 px-4 py-3.5 text-left disabled:cursor-default disabled:opacity-85"
    >
      <div className="min-w-0 flex-1">
        <p
          className={`truncate text-[16px] font-medium leading-snug ${
            isPast ? "text-secondary" : "text-primary"
          }`}
        >
          {event.title}
        </p>
        <div className="mt-0.5 flex items-center gap-2">
          <span className="tnum text-[13px] text-secondary">{primary}</span>
          {relative && (
            <span className="tnum rounded-full bg-accent-soft px-2 py-0.5 text-[11px] font-semibold text-accent">
              {relative}
            </span>
          )}
        </div>
      </div>

      <div className="flex shrink-0 items-center gap-2">
        {event.recurrence && event.recurrence !== "none" && (
          <Repeat
            className="h-3.5 w-3.5 text-tertiary"
            strokeWidth={1.8}
            aria-label={`Repeats ${event.recurrence}`}
          />
        )}
        {event.reminder_offset_min !== null && !isPast && (
          <Bell className="h-4 w-4 text-tertiary" strokeWidth={1.8} aria-label="Reminder set" />
        )}
      </div>
    </button>
  );
}
