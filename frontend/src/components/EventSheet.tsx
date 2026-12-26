import { useEffect, useRef, useState } from "react";
import { Trash2, X } from "lucide-react";
import type { EventItem, Recurrence, ReminderOffset } from "../lib/api";
import { combineLocalDateTime, toLocalDateInput, toLocalTimeInput } from "../lib/agenda";

interface EventSheetProps {
  event: EventItem | null; // null = creating new event
  defaultReminder: ReminderOffset;
  onClose: () => void;
  onSave: (payload: {
    title: string;
    starts_at: number;
    reminder_offset_min: ReminderOffset;
    recurrence: Recurrence;
  }) => Promise<void>;
  onDelete?: () => Promise<void>;
}

const REMINDER_OPTIONS: Array<{ value: ReminderOffset; label: string }> = [
  { value: null, label: "Off" },
  { value: 0, label: "At time" },
  { value: 15, label: "15m" },
  { value: 60, label: "1h" },
  { value: 1440, label: "1d" },
  { value: 43200, label: "30d" },
];

const RECURRENCE_OPTIONS: Array<{ value: Recurrence; label: string }> = [
  { value: "none", label: "None" },
  { value: "daily", label: "Daily" },
  { value: "weekly", label: "Weekly" },
  { value: "monthly", label: "Monthly" },
  { value: "yearly", label: "Yearly" },
];

function computeDefaultDate(): Date {
  const d = new Date();
  d.setSeconds(0, 0);
  if (d.getHours() === 23 && d.getMinutes() >= 30) {
    d.setDate(d.getDate() + 1);
    d.setHours(9, 0, 0, 0);
  } else {
    d.setHours(d.getHours() + 1, 0, 0, 0);
  }
  return d;
}

export function EventSheet({
  event,
  defaultReminder,
  onClose,
  onSave,
  onDelete,
}: EventSheetProps) {
  const initialDate = event ? new Date(event.starts_at * 1000) : computeDefaultDate();

  const [title, setTitle] = useState(event?.title ?? "");
  const [dateStr, setDateStr] = useState(toLocalDateInput(initialDate));
  const [timeStr, setTimeStr] = useState(toLocalTimeInput(initialDate));
  const [reminder, setReminder] = useState<ReminderOffset>(
    event ? event.reminder_offset_min : defaultReminder,
  );
  const [recurrence, setRecurrence] = useState<Recurrence>(event?.recurrence ?? "none");
  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const titleRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const id = window.setTimeout(() => titleRef.current?.focus(), 60);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.clearTimeout(id);
      window.removeEventListener("keydown", onKey);
    };
  }, [onClose]);

  const todayStr = toLocalDateInput(new Date());
  const tomorrowDate = new Date();
  tomorrowDate.setDate(tomorrowDate.getDate() + 1);
  const tomorrowStr = toLocalDateInput(tomorrowDate);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const cleanTitle = title.trim();
    if (!cleanTitle) {
      setError("Enter an event title.");
      titleRef.current?.focus();
      return;
    }
    const startsAt = combineLocalDateTime(dateStr, timeStr);
    if (startsAt === null) {
      setError("Choose a valid date and time.");
      return;
    }

    setError(null);
    setSaving(true);
    try {
      await onSave({
        title: cleanTitle,
        starts_at: startsAt,
        reminder_offset_min: reminder,
        recurrence,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save event.");
      setSaving(false);
    }
  }

  async function handleDelete() {
    if (!onDelete) return;
    if (!confirmDelete) {
      setConfirmDelete(true);
      return;
    }
    setDeleting(true);
    setError(null);
    try {
      await onDelete();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not delete event.");
      setDeleting(false);
    }
  }

  const busy = saving || deleting;

  return (
    <div
      className="scrim-bg fixed inset-0 z-50 flex items-end justify-center sm:items-center sm:p-5"
      onClick={(e) => {
        if (e.target === e.currentTarget && !busy) onClose();
      }}
      role="dialog"
      aria-modal="true"
      aria-label={event ? "Edit event" : "New event"}
    >
      <div className="glass-elevated animate-sheet-in w-full max-w-md rounded-t-[30px] px-5 pb-6 pt-3 sm:rounded-[30px] sm:p-6 safe-bottom">
        <div className="mx-auto mb-3 h-1 w-10 rounded-full bg-current opacity-20 sm:hidden" />

        <div className="mb-5 flex items-center justify-between">
          <h2 className="text-[19px] font-semibold tracking-tight text-primary">
            {event ? "Edit Event" : "New Event"}
          </h2>
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            aria-label="Close"
            className="glass-control flex h-9 w-9 cursor-pointer items-center justify-center rounded-full text-secondary"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <form onSubmit={handleSubmit} className="space-y-4">
          <div>
            <input
              ref={titleRef}
              type="text"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              maxLength={140}
              placeholder="Event title"
              aria-label="Event title"
              disabled={busy}
              className="glass-input min-h-[48px] w-full rounded-2xl px-4 py-3 text-[16px] font-medium placeholder:text-tertiary"
            />
            {title.length >= 110 && (
              <p className="tnum mt-1 text-right text-[11px] text-tertiary">
                {title.length} / 140
              </p>
            )}
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1.5 flex items-center justify-between">
                <label htmlFor="ev-date" className="text-[12px] font-semibold text-secondary">
                  Date
                </label>
                <div className="flex gap-1">
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => setDateStr(todayStr)}
                    className={`cursor-pointer rounded-full px-2 py-0.5 text-[11px] font-medium ${
                      dateStr === todayStr ? "pill-btn-active" : "pill-btn"
                    }`}
                  >
                    Today
                  </button>
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => setDateStr(tomorrowStr)}
                    className={`cursor-pointer rounded-full px-2 py-0.5 text-[11px] font-medium ${
                      dateStr === tomorrowStr ? "pill-btn-active" : "pill-btn"
                    }`}
                  >
                    Tmrw
                  </button>
                </div>
              </div>
              <input
                id="ev-date"
                type="date"
                value={dateStr}
                onChange={(e) => setDateStr(e.target.value)}
                disabled={busy}
                required
                className="glass-input tnum min-h-[46px] w-full rounded-2xl px-3.5 py-2.5 text-[15px]"
              />
            </div>

            <div>
              <label
                htmlFor="ev-time"
                className="mb-1.5 block text-[12px] font-semibold text-secondary"
              >
                Start time
              </label>
              <input
                id="ev-time"
                type="time"
                value={timeStr}
                onChange={(e) => setTimeStr(e.target.value)}
                disabled={busy}
                required
                className="glass-input tnum min-h-[46px] w-full rounded-2xl px-3.5 py-2.5 text-[15px]"
              />
            </div>
          </div>

          <div>
            <span className="mb-1.5 block text-[12px] font-semibold text-secondary">Reminder</span>
            <div className="grid grid-cols-3 gap-1.5 sm:grid-cols-6">
              {REMINDER_OPTIONS.map((opt) => {
                const active = reminder === opt.value;
                return (
                  <button
                    key={String(opt.value)}
                    type="button"
                    disabled={busy}
                    onClick={() => setReminder(opt.value)}
                    className={`min-h-[40px] cursor-pointer rounded-xl px-1 text-[12px] font-semibold ${
                      active ? "pill-btn-active" : "pill-btn"
                    }`}
                  >
                    {opt.label}
                  </button>
                );
              })}
            </div>
          </div>

          <div>
            <span className="mb-1.5 block text-[12px] font-semibold text-secondary">Repeat</span>
            <div className="grid grid-cols-5 gap-1.5">
              {RECURRENCE_OPTIONS.map((opt) => {
                const active = recurrence === opt.value;
                return (
                  <button
                    key={opt.value}
                    type="button"
                    disabled={busy}
                    onClick={() => setRecurrence(opt.value)}
                    className={`min-h-[40px] cursor-pointer rounded-xl px-1 text-[12px] font-semibold ${
                      active ? "pill-btn-active" : "pill-btn"
                    }`}
                  >
                    {opt.label}
                  </button>
                );
              })}
            </div>
          </div>

          {error && (
            <p role="alert" className="rounded-xl bg-danger-soft px-3.5 py-2.5 text-[13px] text-danger">
              {error}
            </p>
          )}

          <div className="flex items-center gap-2.5 pt-2">
            {event && onDelete && (
              <button
                type="button"
                disabled={busy}
                onClick={handleDelete}
                className={`flex min-h-[48px] cursor-pointer items-center justify-center gap-1.5 rounded-2xl px-4 text-[14px] font-semibold transition-colors ${
                  confirmDelete
                    ? "bg-danger-soft text-danger"
                    : "glass-control text-danger"
                }`}
              >
                <Trash2 className="h-4 w-4" />
                <span>{deleting ? "…" : confirmDelete ? "Confirm" : "Delete"}</span>
              </button>
            )}

            <button
              type="button"
              disabled={busy}
              onClick={onClose}
              className="glass-control min-h-[48px] flex-1 cursor-pointer rounded-2xl px-4 text-[15px] font-semibold text-secondary"
            >
              Cancel
            </button>

            <button
              type="submit"
              disabled={busy}
              className="btn-primary min-h-[48px] flex-1 cursor-pointer rounded-2xl px-5 text-[15px] font-semibold disabled:opacity-60"
            >
              {saving ? "Saving…" : "Save"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
