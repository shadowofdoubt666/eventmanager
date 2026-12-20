import { useState } from "react";
import { ChevronDown, ChevronRight, Plus } from "lucide-react";
import type { EventItem } from "../lib/api";
import { groupEvents } from "../lib/agenda";
import { EventRow } from "./EventRow";

interface AgendaListProps {
  events: EventItem[];
  nowMs: number;
  isOffline: boolean;
  onSelectEvent: (ev: EventItem) => void;
  onNewEvent: () => void;
  onClearPast: () => Promise<void>;
}

const UPCOMING_SECTIONS: Array<{
  key: "today" | "tomorrow" | "thisWeek" | "later";
  label: string;
}> = [
  { key: "today", label: "Today" },
  { key: "tomorrow", label: "Tomorrow" },
  { key: "thisWeek", label: "This Week" },
  { key: "later", label: "Later" },
];

export function AgendaList({
  events,
  nowMs,
  isOffline,
  onSelectEvent,
  onNewEvent,
  onClearPast,
}: AgendaListProps) {
  const [pastOpen, setPastOpen] = useState(false);
  const [confirmClear, setConfirmClear] = useState(false);
  const [clearing, setClearing] = useState(false);

  const groups = groupEvents(events, nowMs);
  const hasUpcoming =
    groups.today.length > 0 ||
    groups.tomorrow.length > 0 ||
    groups.thisWeek.length > 0 ||
    groups.later.length > 0;

  async function handleClearClick() {
    if (!confirmClear) {
      setConfirmClear(true);
      window.setTimeout(() => setConfirmClear(false), 4000);
      return;
    }
    setClearing(true);
    try {
      await onClearPast();
      setConfirmClear(false);
      setPastOpen(false);
    } finally {
      setClearing(false);
    }
  }

  return (
    <main className="mx-auto w-full max-w-xl px-5 pb-28">
      {!hasUpcoming ? (
        <section className="glass-surface mt-8 rounded-[28px] px-7 py-12 text-center animate-sheet-in">
          <p className="text-[17px] font-medium text-primary">No upcoming events</p>
          <p className="mt-1 text-[14px] text-secondary">
            Add an event to keep your next plans in view.
          </p>
          {!isOffline && (
            <button
              type="button"
              onClick={onNewEvent}
              className="btn-primary mt-6 inline-flex min-h-[44px] cursor-pointer items-center gap-2 rounded-full px-5 py-2.5 text-[15px] font-semibold"
            >
              <Plus className="h-4 w-4" strokeWidth={2.4} />
              <span>New Event</span>
            </button>
          )}
        </section>
      ) : (
        <div className="space-y-6">
          {UPCOMING_SECTIONS.map(({ key, label }) => {
            const list = groups[key];
            if (list.length === 0) return null;
            return (
              <section key={key} aria-label={label}>
                <h2 className="mb-2 px-1 text-[12px] font-semibold uppercase tracking-[0.07em] text-secondary">
                  {label}
                </h2>
                <div className="glass-surface divide-y glass-divider overflow-hidden rounded-[24px]">
                  {list.map((ev) => (
                    <EventRow
                      key={ev.id}
                      event={ev}
                      section={key}
                      nowMs={nowMs}
                      disabled={isOffline}
                      onSelect={onSelectEvent}
                    />
                  ))}
                </div>
              </section>
            );
          })}
        </div>
      )}

      {groups.past.length > 0 && (
        <section className="mt-8" aria-label="Past events">
          <div className="mb-2 flex items-center justify-between px-1">
            <button
              type="button"
              onClick={() => setPastOpen((v) => !v)}
              className="flex min-h-[36px] cursor-pointer items-center gap-1.5 text-[12px] font-semibold uppercase tracking-[0.07em] text-tertiary hover:text-secondary"
            >
              {pastOpen ? (
                <ChevronDown className="h-3.5 w-3.5" />
              ) : (
                <ChevronRight className="h-3.5 w-3.5" />
              )}
              <span>Past</span>
              <span className="tnum">({groups.past.length})</span>
            </button>

            {pastOpen && !isOffline && (
              <button
                type="button"
                disabled={clearing}
                onClick={handleClearClick}
                className={`min-h-[36px] cursor-pointer rounded-full px-3 text-[12px] font-semibold ${
                  confirmClear
                    ? "bg-danger-soft text-danger"
                    : "text-tertiary hover:text-danger"
                }`}
              >
                {clearing ? "Clearing…" : confirmClear ? "Confirm clear" : "Clear past"}
              </button>
            )}
          </div>

          {pastOpen && (
            <div className="glass-surface divide-y glass-divider overflow-hidden rounded-[24px] opacity-80">
              {groups.past.map((ev) => (
                <EventRow
                  key={ev.id}
                  event={ev}
                  section="past"
                  nowMs={nowMs}
                  disabled={isOffline}
                  onSelect={onSelectEvent}
                />
              ))}
            </div>
          )}
        </section>
      )}
    </main>
  );
}
