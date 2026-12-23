import { useCallback, useEffect, useState } from "react";
import { Plus } from "lucide-react";
import {
  api,
  ApiError,
  OfflineError,
  setCsrfToken,
  type EventItem,
  type Recurrence,
  type ReminderOffset,
  type UserProfile,
  type UserQuotas,
} from "./lib/api";
import { appUrl, getRelativeRoute } from "./lib/basePath";
import { clearSnapshot, loadSnapshot, saveSnapshot } from "./lib/offlineDb";
import {
  getActivePushSubscription,
  registerServiceWorker,
  subscribeBrowserPush,
  unsubscribeBrowserPush,
} from "./lib/push";
import { AuthScreen } from "./components/AuthScreen";
import { Header } from "./components/Header";
import { AgendaList } from "./components/AgendaList";
import { EventSheet } from "./components/EventSheet";
import { PushPopover } from "./components/PushPopover";
import { AccountMenu } from "./components/AccountMenu";
import { LegalPage } from "./components/LegalPage";

type LegalRoute = "privacy" | "terms" | null;

function readLegalRoute(): LegalRoute {
  const rel = getRelativeRoute();
  if (rel === "/privacy") return "privacy";
  if (rel === "/terms") return "terms";
  return null;
}

export function App() {
  const [legalPage, setLegalPage] = useState<LegalRoute>(() => readLegalRoute());
  const [loading, setLoading] = useState(true);
  const [user, setUser] = useState<UserProfile | null>(null);
  const [quotas, setQuotas] = useState<UserQuotas | null>(null);
  const [vapidPublicKey, setVapidPublicKey] = useState("");
  const [serverPushEnabled, setServerPushEnabled] = useState(false);
  const [pushActive, setPushActive] = useState(false);
  const [events, setEvents] = useState<EventItem[]>([]);
  const [isOffline, setIsOffline] = useState(!navigator.onLine);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [authError, setAuthError] = useState<string | null>(() => {
    const params = new URLSearchParams(window.location.search);
    return params.get("auth_error");
  });

  const [sheetOpen, setSheetOpen] = useState(false);
  const [editingEvent, setEditingEvent] = useState<EventItem | null>(null);
  const [pushPopoverOpen, setPushPopoverOpen] = useState(false);
  const [accountMenuOpen, setAccountMenuOpen] = useState(false);

  const navigateLegal = useCallback((page: LegalRoute) => {
    const target = page ? appUrl(`/${page}`) : appUrl("/");
    window.history.pushState({}, "", target);
    setLegalPage(page);
  }, []);

  useEffect(() => {
    const onPop = () => setLegalPage(readLegalRoute());
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);

  const syncAll = useCallback(async () => {
    try {
      const me = await api.getMe();
      setCsrfToken(me.csrf_token);
      setUser(me.user);
      setQuotas(me.quotas);
      setVapidPublicKey(me.vapid_public_key);
      setServerPushEnabled(me.push_enabled);
      setIsOffline(false);

      // Clear transient auth_error query param once authenticated
      if (window.location.search.includes("auth_error=")) {
        window.history.replaceState({}, "", appUrl("/"));
        setAuthError(null);
      }

      const evRes = await api.listEvents();
      setEvents(evRes.events);
      void saveSnapshot(me.user, evRes.events);

      // Keep stored IANA timezone synced with device timezone for push formatting
      const deviceTZ = Intl.DateTimeFormat().resolvedOptions().timeZone;
      if (deviceTZ && deviceTZ !== me.user.timezone) {
        api.updateTimezone(deviceTZ).catch(() => undefined);
      }

      const sub = await getActivePushSubscription();
      setPushActive(Boolean(sub));
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        setUser(null);
        setEvents([]);
        setQuotas(null);
        setCsrfToken("");
        void clearSnapshot();
        setIsOffline(false);
      } else if (err instanceof OfflineError) {
        setIsOffline(true);
        const snap = await loadSnapshot();
        if (snap) {
          setUser(snap.user);
          setEvents(snap.events);
        }
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void registerServiceWorker();
    void syncAll();
  }, [syncAll]);

  // Refresh clock every 30s and re-sync when coming back online or foregrounding PWA
  useEffect(() => {
    const timer = window.setInterval(() => setNowMs(Date.now()), 30000);
    const onOnline = () => {
      setIsOffline(false);
      void syncAll();
    };
    const onOffline = () => setIsOffline(true);
    const onVisible = () => {
      if (document.visibilityState === "visible") {
        setNowMs(Date.now());
        if (navigator.onLine) void syncAll();
      }
    };

    window.addEventListener("online", onOnline);
    window.addEventListener("offline", onOffline);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.clearInterval(timer);
      window.removeEventListener("online", onOnline);
      window.removeEventListener("offline", onOffline);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [syncAll]);

  // Desktop shortcut: press "n" to create a new event
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!user || isOffline || sheetOpen || legalPage) return;
      const tag = (e.target as HTMLElement | null)?.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;
      if (e.key === "n" && !e.metaKey && !e.ctrlKey && !e.altKey) {
        e.preventDefault();
        setEditingEvent(null);
        setSheetOpen(true);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [user, isOffline, sheetOpen, legalPage]);

  async function refreshEventsAndQuotas() {
    const [me, evRes] = await Promise.all([api.getMe(), api.listEvents()]);
    setCsrfToken(me.csrf_token);
    setQuotas(me.quotas);
    setEvents(evRes.events);
    if (user) {
      void saveSnapshot(me.user, evRes.events);
    }
  }

  async function handleSaveEvent(payload: {
    title: string;
    starts_at: number;
    reminder_offset_min: ReminderOffset;
    recurrence: Recurrence;
  }) {
    if (editingEvent) {
      await api.updateEvent(editingEvent.id, payload);
    } else {
      await api.createEvent(payload);
    }
    setSheetOpen(false);
    setEditingEvent(null);
    await refreshEventsAndQuotas();
  }

  async function handleDeleteEvent() {
    if (!editingEvent) return;
    await api.deleteEvent(editingEvent.id);
    setSheetOpen(false);
    setEditingEvent(null);
    await refreshEventsAndQuotas();
  }

  async function handleClearPast() {
    await api.deletePastEvents();
    await refreshEventsAndQuotas();
  }

  async function handleEnablePush() {
    if (!vapidPublicKey) throw new Error("Server VAPID key missing.");
    const sub = await subscribeBrowserPush(vapidPublicKey);
    await api.subscribePush(sub);
    setPushActive(true);
  }

  async function handleDisablePush() {
    const endpoint = await unsubscribeBrowserPush();
    if (endpoint) {
      await api.unsubscribePush(endpoint);
    }
    setPushActive(false);
  }

  async function handleSignOut(allDevices: boolean) {
    try {
      if (allDevices) {
        await api.logoutAll();
      } else {
        await api.logout();
      }
    } finally {
      await clearSnapshot();
      setCsrfToken("");
      setUser(null);
      setEvents([]);
      setQuotas(null);
      setAccountMenuOpen(false);
    }
  }

  async function handleDeleteAccount() {
    await api.deleteAccount();
    await clearSnapshot();
    setCsrfToken("");
    setUser(null);
    setEvents([]);
    setQuotas(null);
    setAccountMenuOpen(false);
  }

  if (legalPage) {
    return <LegalPage page={legalPage} onBack={() => navigateLegal(null)} />;
  }

  if (loading) {
    return (
      <div className="liquid-canvas flex min-h-dvh items-center justify-center">
        <div className="glass-surface h-11 w-11 animate-pulse rounded-2xl" />
      </div>
    );
  }

  if (!user) {
    return <AuthScreen authError={authError} onNavigateLegal={navigateLegal} />;
  }

  return (
    <div className="liquid-canvas min-h-dvh">
      <Header
        user={user}
        isOffline={isOffline}
        pushActive={pushActive}
        onTogglePushPopover={() => {
          setAccountMenuOpen(false);
          setPushPopoverOpen((v) => !v);
        }}
        onToggleAccountMenu={() => {
          setPushPopoverOpen(false);
          setAccountMenuOpen((v) => !v);
        }}
      />

      {isOffline && (
        <div className="mx-auto mb-4 max-w-xl px-5">
          <div className="glass-surface rounded-2xl px-4 py-2.5 text-[13px] text-secondary">
            Offline — viewing saved events. Editing resumes when reconnected.
          </div>
        </div>
      )}

      <AgendaList
        events={events}
        nowMs={nowMs}
        isOffline={isOffline}
        onSelectEvent={(ev) => {
          if (isOffline) return;
          setEditingEvent(ev);
          setSheetOpen(true);
        }}
        onNewEvent={() => {
          setEditingEvent(null);
          setSheetOpen(true);
        }}
        onClearPast={handleClearPast}
      />

      {!isOffline && (
        <button
          type="button"
          onClick={() => {
            setEditingEvent(null);
            setSheetOpen(true);
          }}
          aria-label="New event"
          className="btn-primary fab-safe fixed z-30 flex h-14 w-14 cursor-pointer items-center justify-center rounded-full"
        >
          <Plus className="h-6 w-6" strokeWidth={2.5} />
        </button>
      )}

      {sheetOpen && (
        <EventSheet
          event={editingEvent}
          defaultReminder={pushActive ? 15 : null}
          onClose={() => {
            setSheetOpen(false);
            setEditingEvent(null);
          }}
          onSave={handleSaveEvent}
          onDelete={editingEvent ? handleDeleteEvent : undefined}
        />
      )}

      {pushPopoverOpen && (
        <PushPopover
          serverPushEnabled={serverPushEnabled}
          isOffline={isOffline}
          pushActive={pushActive}
          onEnable={handleEnablePush}
          onDisable={handleDisablePush}
          onSendTest={async () => {
            const res = await api.testPush();
            return res.delivered;
          }}
          onClose={() => setPushPopoverOpen(false)}
        />
      )}

      {accountMenuOpen && (
        <AccountMenu
          user={user}
          quotas={quotas}
          isOffline={isOffline}
          onSignOut={() => handleSignOut(false)}
          onSignOutAll={() => handleSignOut(true)}
          onDeleteAccount={handleDeleteAccount}
          onNavigateLegal={navigateLegal}
          onClose={() => setAccountMenuOpen(false)}
        />
      )}
    </div>
  );
}

export default App;
