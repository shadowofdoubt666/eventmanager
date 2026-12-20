import { ArrowLeft } from "lucide-react";

interface LegalPageProps {
  page: "privacy" | "terms";
  onBack: () => void;
}

export function LegalPage({ page, onBack }: LegalPageProps) {
  const isPrivacy = page === "privacy";

  return (
    <div className="liquid-canvas min-h-dvh px-5 py-8 safe-top safe-bottom">
      <div className="mx-auto max-w-xl">
        <button
          type="button"
          onClick={onBack}
          className="glass-control mb-6 inline-flex min-h-[42px] cursor-pointer items-center gap-2 rounded-full px-4 text-[14px] font-semibold text-primary"
        >
          <ArrowLeft className="h-4 w-4" />
          <span>Back</span>
        </button>

        <article className="glass-surface space-y-5 rounded-[28px] p-6 sm:p-8">
          <h1 className="text-[24px] font-semibold tracking-tight text-primary">
            {isPrivacy ? "Privacy Policy" : "Terms of Service"}
          </h1>

          {isPrivacy ? (
            <div className="space-y-4 text-[14px] leading-relaxed text-secondary">
              <p>
                EventManager collects only the minimum data needed to sign you in and deliver your
                event reminders.
              </p>
              <p>
                <strong className="font-semibold text-primary">Google Sign-In:</strong> We request
                only basic profile scopes (<code>openid</code>, <code>email</code>,{" "}
                <code>profile</code>) to identify your account. We never request access to, read,
                or sync with Google Calendar.
              </p>
              <p>
                <strong className="font-semibold text-primary">Stored Data:</strong> Your account
                record (Google ID, email, display name, avatar URL, timezone), the events you
                create (title, start time, reminder preference), active session hashes, and optional
                Web Push subscription endpoints.
              </p>
              <p>
                <strong className="font-semibold text-primary">Local Offline Cache:</strong> Your
                browser stores a local read-only copy of your events in IndexedDB for offline
                viewing. Signing out immediately wipes this local cache.
              </p>
              <p>
                <strong className="font-semibold text-primary">Deletion:</strong> You may
                permanently delete your account and all associated events, sessions, and push
                subscriptions at any time from the account menu.
              </p>
            </div>
          ) : (
            <div className="space-y-4 text-[14px] leading-relaxed text-secondary">
              <p>
                EventManager is provided as a self-hosted personal event agenda service on an
                &ldquo;as is&rdquo; basis without warranties of uninterrupted availability.
              </p>
              <p>
                <strong className="font-semibold text-primary">Acceptable Use:</strong> Do not abuse
                service quotas, attempt unauthorized access, or automate excessive requests against
                this server. Per-account limits apply to events, active sessions, and push devices.
              </p>
              <p>
                <strong className="font-semibold text-primary">Notifications:</strong> Web Push
                delivery depends on your device, browser, and third-party push gateways (Apple,
                Google, Mozilla) and should not be relied upon for life-critical alerts.
              </p>
              <p>
                <strong className="font-semibold text-primary">Account Control:</strong> You retain
                ownership of your events and may remove them or delete your account at any time.
              </p>
            </div>
          )}
        </article>
      </div>
    </div>
  );
}
