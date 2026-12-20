import { Bell, BellRing, WifiOff } from "lucide-react";
import type { UserProfile } from "../lib/api";

interface HeaderProps {
  user: UserProfile;
  isOffline: boolean;
  pushActive: boolean;
  onTogglePushPopover: () => void;
  onToggleAccountMenu: () => void;
}

export function Header({
  user,
  isOffline,
  pushActive,
  onTogglePushPopover,
  onToggleAccountMenu,
}: HeaderProps) {
  const initial = (user.name || user.email || "U").trim().charAt(0).toUpperCase();

  return (
    <header className="mx-auto flex w-full max-w-xl items-center justify-between px-5 pb-4 safe-top">
      <div className="flex items-center gap-2.5">
        <h1 className="text-[28px] font-semibold tracking-tight text-primary">Events</h1>
        {isOffline && (
          <span className="glass-control inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[12px] font-medium text-secondary">
            <WifiOff className="h-3.5 w-3.5" aria-hidden="true" />
            <span>Offline</span>
          </span>
        )}
      </div>

      <div className="flex items-center gap-2.5">
        <button
          type="button"
          onClick={onTogglePushPopover}
          aria-label="Notifications"
          className="glass-control relative flex h-11 w-11 cursor-pointer items-center justify-center rounded-full text-primary"
        >
          {pushActive ? (
            <BellRing className="h-[19px] w-[19px] text-accent" strokeWidth={1.9} />
          ) : (
            <Bell className="h-[19px] w-[19px] text-secondary" strokeWidth={1.8} />
          )}
          {pushActive && (
            <span className="absolute right-2.5 top-2.5 h-2 w-2 rounded-full bg-[#0a84ff]" />
          )}
        </button>

        <button
          type="button"
          onClick={onToggleAccountMenu}
          aria-label="Account"
          className="glass-control flex h-11 w-11 cursor-pointer items-center justify-center overflow-hidden rounded-full text-[15px] font-semibold text-primary"
        >
          {user.avatar_url ? (
            <img
              src={user.avatar_url}
              alt={user.name || user.email}
              referrerPolicy="no-referrer"
              className="h-full w-full object-cover"
            />
          ) : (
            <span>{initial}</span>
          )}
        </button>
      </div>
    </header>
  );
}
