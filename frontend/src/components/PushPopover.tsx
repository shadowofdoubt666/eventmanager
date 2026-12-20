import { useEffect, useState } from "react";
import { Bell, BellOff, Send } from "lucide-react";
import { detectPushEnvironment } from "../lib/push";

interface PushPopoverProps {
  serverPushEnabled: boolean;
  isOffline: boolean;
  pushActive: boolean;
  onEnable: () => Promise<void>;
  onDisable: () => Promise<void>;
  onSendTest: () => Promise<number>;
  onClose: () => void;
}

export function PushPopover({
  serverPushEnabled,
  isOffline,
  pushActive,
  onEnable,
  onDisable,
  onSendTest,
  onClose,
}: PushPopoverProps) {
  const [busy, setBusy] = useState(false);
  const [statusMsg, setStatusMsg] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const env = detectPushEnvironment();

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  async function handleToggle() {
    setBusy(true);
    setErrorMsg(null);
    setStatusMsg(null);
    try {
      if (pushActive) {
        await onDisable();
        setStatusMsg("Disabled on this device.");
      } else {
        await onEnable();
        setStatusMsg("Notifications enabled.");
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : "Notification update failed.");
    } finally {
      setBusy(false);
    }
  }

  async function handleTest() {
    setBusy(true);
    setErrorMsg(null);
    setStatusMsg(null);
    try {
      const delivered = await onSendTest();
      setStatusMsg(delivered > 0 ? "Test notification sent." : "No devices accepted the push.");
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : "Could not send test.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div
      className="fixed inset-0 z-40"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="mx-auto flex w-full max-w-xl justify-end px-5 pt-20">
        <div
          role="dialog"
          aria-label="Notification settings"
          className="glass-elevated animate-sheet-in w-full max-w-[300px] rounded-[24px] p-4"
        >
          <p className="text-[14px] font-semibold text-primary">Notifications</p>

          {!serverPushEnabled ? (
            <p className="mt-2 text-[13px] leading-relaxed text-secondary">
              Web Push is not configured on this server yet.
            </p>
          ) : env.needsIOSInstall ? (
            <p className="mt-2 text-[13px] leading-relaxed text-secondary">
              Tap Share → Add to Home Screen in Safari to enable notifications on iPhone.
            </p>
          ) : !env.supported ? (
            <p className="mt-2 text-[13px] leading-relaxed text-secondary">
              Web Push is not supported in this browser.
            </p>
          ) : (
            <div className="mt-3 space-y-2.5">
              <p className="text-[12px] text-secondary">
                {pushActive
                  ? "Active on this device."
                  : "Receive reminders for upcoming events on this device."}
              </p>

              <button
                type="button"
                disabled={busy || isOffline}
                onClick={handleToggle}
                className={`flex min-h-[44px] w-full cursor-pointer items-center justify-center gap-2 rounded-2xl px-4 text-[14px] font-semibold disabled:opacity-50 ${
                  pushActive ? "glass-control text-secondary" : "btn-primary"
                }`}
              >
                {pushActive ? (
                  <>
                    <BellOff className="h-4 w-4" />
                    <span>{busy ? "Updating…" : "Disable on this device"}</span>
                  </>
                ) : (
                  <>
                    <Bell className="h-4 w-4" />
                    <span>{busy ? "Enabling…" : "Enable notifications"}</span>
                  </>
                )}
              </button>

              {pushActive && (
                <button
                  type="button"
                  disabled={busy || isOffline}
                  onClick={handleTest}
                  className="glass-control flex min-h-[42px] w-full cursor-pointer items-center justify-center gap-2 rounded-2xl px-4 text-[13px] font-semibold text-primary disabled:opacity-50"
                >
                  <Send className="h-3.5 w-3.5" />
                  <span>Send test</span>
                </button>
              )}
            </div>
          )}

          {statusMsg && <p className="mt-2.5 text-[12px] font-medium text-accent">{statusMsg}</p>}
          {errorMsg && <p className="mt-2.5 text-[12px] font-medium text-danger">{errorMsg}</p>}
        </div>
      </div>
    </div>
  );
}
